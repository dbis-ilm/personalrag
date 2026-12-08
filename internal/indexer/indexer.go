// Package indexer keeps the index in sync with the collections' folders: a
// scan compares files with the index (size/mtime first, hash on change) and
// queues new or changed files; one worker indexes them, so indexing never
// competes with itself for the embedding model.
package indexer

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dbis-ilm/askyourdocs"
	"github.com/firebase/genkit/go/core"
	"github.com/firebase/genkit/go/genkit"

	"github.com/dbis-ilm/personalrag/internal/ingest"
	"github.com/dbis-ilm/personalrag/internal/ocr"
	"github.com/dbis-ilm/personalrag/internal/paths"
	"github.com/dbis-ilm/personalrag/internal/store"
	"github.com/dbis-ilm/personalrag/internal/watcher"
)

const (
	chunkSize    = 1200
	chunkOverlap = 150
)

// Progress is what the UI shows about the worker.
type Progress struct {
	Active     bool   `json:"active"`
	Paused     bool   `json:"paused"`
	Collection string `json:"collection"`
	Done       int    `json:"done"`
	Total      int    `json:"total"`
	Current    string `json:"current"`
}

type job struct {
	path         string
	collectionID string
}

// fileInput / fileResult are the indexFile flow's input and output.
type fileInput struct {
	Path         string `json:"path"`
	DocumentID   int64  `json:"documentId"`
	CollectionID string `json:"collectionId"`
}

type fileResult struct {
	Chunks int  `json:"chunks"`
	OCR    bool `json:"ocr"`   // scanned, no text recognition here
	OCRed  bool `json:"ocred"` // text came from text recognition
}

type Indexer struct {
	st         *store.Store
	flow       *core.Flow[fileInput, fileResult, struct{}]
	onProgress func(Progress)
	onChange   func()

	mu       sync.Mutex
	queue    []job
	queued   map[string]bool
	paused   bool
	done     int
	current  job
	busy     bool
	wake     chan struct{}
	collName map[string]string
	scanning sync.Mutex
	offline  map[string]bool // folders that were not reachable at their last scan
	excludes []string        // user patterns, matched against file and folder names
	watch    *watcher.Watcher
}

// New creates an indexer and defines its "indexFile" flow on g (askyourdocs
// steps run inside a flow). onProgress and onChange may be nil; onChange is
// called whenever documents were added, updated or removed.
func New(g *genkit.Genkit, st *store.Store, onProgress func(Progress), onChange func()) *Indexer {
	ix := &Indexer{
		st: st, onProgress: onProgress, onChange: onChange,
		queued: map[string]bool{}, wake: make(chan struct{}, 1), collName: map[string]string{},
	}
	ix.flow = genkit.DefineFlow(g, "indexFile", func(ctx context.Context, in fileInput) (fileResult, error) {
		paras, ocred, err := ingest.Extract(ctx, in.Path)
		if errors.Is(err, ingest.ErrNeedsOCR) {
			_, err := st.DeleteChunks(ctx, in.DocumentID)
			return fileResult{OCR: true}, err
		}
		if err != nil {
			return fileResult{}, err
		}
		src := &ingest.FileSource{Path: in.Path, DocumentID: in.DocumentID, CollectionID: in.CollectionID, Paragraphs: paras}
		n, _, err := askyourdocs.IndexSource(ctx, st, src, chunkSize, chunkOverlap, nil)
		return fileResult{Chunks: n, OCRed: ocred}, err
	})
	return ix
}

// Run processes the queue until ctx ends.
func (ix *Indexer) Run(ctx context.Context) {
	for {
		j, ok := ix.next()
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-ix.wake:
				continue
			}
		}
		ix.process(ctx, j)
		ix.mu.Lock()
		ix.busy = false
		ix.done++
		if len(ix.queue) == 0 {
			ix.done = 0
		}
		ix.mu.Unlock()
		ix.emit()
		if ix.onChange != nil {
			ix.onChange()
		}
		if ctx.Err() != nil {
			return
		}
	}
}

func (ix *Indexer) next() (job, bool) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.paused || len(ix.queue) == 0 {
		return job{}, false
	}
	j := ix.queue[0]
	ix.queue = ix.queue[1:]
	delete(ix.queued, j.path)
	ix.current, ix.busy = j, true
	return j, true
}

func (ix *Indexer) signal() {
	select {
	case ix.wake <- struct{}{}:
	default:
	}
}

// SetExcludes sets name patterns (filepath.Match syntax, e.g. "*.tmp",
// "Archiv") that skip matching files and folders on the next scan; already
// indexed documents that now match are removed then.
func (ix *Indexer) SetExcludes(patterns []string) {
	ix.mu.Lock()
	ix.excludes = append([]string(nil), patterns...)
	ix.mu.Unlock()
}

func (ix *Indexer) excluded(name string) bool {
	ix.mu.Lock()
	pats := ix.excludes
	ix.mu.Unlock()
	return ingest.MatchesAny(name, pats)
}

// Enqueue adds files; front puts them ahead of the background backlog
// (files the user just dropped).
func (ix *Indexer) Enqueue(paths []string, collectionID string, front bool) {
	ix.mu.Lock()
	var jobs []job
	for _, p := range paths {
		if ix.queued[p] {
			continue
		}
		ix.queued[p] = true
		jobs = append(jobs, job{path: p, collectionID: collectionID})
	}
	if front {
		ix.queue = append(jobs, ix.queue...)
	} else {
		ix.queue = append(ix.queue, jobs...)
	}
	ix.mu.Unlock()
	ix.emit()
	ix.signal()
}

func (ix *Indexer) SetPaused(p bool) {
	ix.mu.Lock()
	ix.paused = p
	ix.mu.Unlock()
	ix.emit()
	ix.signal()
}

func (ix *Indexer) Progress() Progress {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.progressLocked()
}

func (ix *Indexer) progressLocked() Progress {
	p := Progress{Paused: ix.paused, Done: ix.done, Total: ix.done + len(ix.queue)}
	if ix.busy {
		p.Total++
		p.Active = true
		p.Current = filepath.Base(ix.current.path)
		p.Collection = ix.collName[ix.current.collectionID]
	} else if len(ix.queue) > 0 {
		p.Active = true
		p.Collection = ix.collName[ix.queue[0].collectionID]
	}
	return p
}

func (ix *Indexer) emit() {
	if ix.onProgress != nil {
		ix.onProgress(ix.Progress())
	}
}

// ScanAll scans every collection's folders.
func (ix *Indexer) ScanAll(ctx context.Context) error {
	colls, err := ix.st.Collections(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range colls {
		if err := ix.ScanCollection(ctx, c); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ScanCollection compares a collection's folders with the index, queues new
// and changed files and removes documents whose files are gone.
func (ix *Indexer) ScanCollection(ctx context.Context, c store.Collection) error {
	ix.scanning.Lock()
	defer ix.scanning.Unlock()
	ix.mu.Lock()
	ix.collName[c.ID] = c.Name
	ix.mu.Unlock()

	known, err := ix.st.Documents(ctx, c.ID, "")
	if err != nil {
		return err
	}
	byPath := make(map[string]store.Document, len(known))
	for _, d := range known {
		byPath[d.Path] = d
	}
	seen := map[string]bool{}
	var todo []string
	changed := false

	// A folder that cannot be reached (unmounted network drive, sync client
	// not running, disk unplugged) says nothing about its files: keep them.
	var offline []string
	for _, root := range c.Folders {
		ok := reachable(root)
		if ix.setOffline(root, !ok) {
			changed = true
		}
		if !ok {
			slog.Warn("scan: folder not reachable, keeping its documents", "collection", c.ID)
			offline = append(offline, root)
			continue
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				slog.Warn("scan: skipping", "path", path, "err", err)
				if d != nil && d.IsDir() && path != root {
					return fs.SkipDir
				}
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.IsDir() {
				if path != root && (ingest.SkipDir(d.Name()) || ix.excluded(d.Name())) {
					return fs.SkipDir
				}
				return nil
			}
			if ingest.SkipFile(d.Name()) || !ingest.Supported(path) || ix.excluded(d.Name()) {
				return nil
			}
			info, err := d.Info()
			if err != nil || info.Size() > ingest.MaxFileSize {
				return nil
			}
			seen[path] = true
			doc, ok := byPath[path]
			queue, added, err := ix.check(ctx, path, info, c.ID, doc, ok)
			if err != nil {
				return err
			}
			changed = changed || added
			if queue {
				todo = append(todo, path)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}

	removed := 0
	for path, d := range byPath {
		if !seen[path] && !withinAny(path, offline) {
			if err := ix.st.DeleteDocument(ctx, d.ID); err != nil {
				return err
			}
			changed = true
			removed++
		}
	}
	if changed && ix.onChange != nil {
		ix.onChange()
	}
	// Counts only: file names stay out of the log at info.
	slog.Info("scan done", "collection", c.ID, "files", len(seen), "queued", len(todo), "removed", removed)
	ix.Enqueue(todo, c.ID, false)
	ix.RefreshWatch(ctx)
	return nil
}

// setOffline records whether root was unreachable at its last scan and
// reports whether that differs from before.
func (ix *Indexer) setOffline(root string, off bool) bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.offline[root] == off {
		return false
	}
	if ix.offline == nil {
		ix.offline = map[string]bool{}
	}
	if off {
		ix.offline[root] = true
	} else {
		delete(ix.offline, root)
	}
	return true
}

// Offline reports whether root was unreachable at its last scan, so its
// documents are kept but not refreshed.
func (ix *Indexer) Offline(root string) bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.offline[root]
}

// reachable reports whether root is an accessible folder.
func reachable(root string) bool {
	info, err := os.Stat(root)
	return err == nil && info.IsDir()
}

func withinAny(path string, roots []string) bool {
	for _, r := range roots {
		if paths.Within(path, r) {
			return true
		}
	}
	return false
}

// check decides whether a file needs indexing: new files get a pending
// document row (added), changed ones are queued unless only their mtime
// moved and the content hash is unchanged.
func (ix *Indexer) check(ctx context.Context, path string, info fs.FileInfo, collectionID string, doc store.Document, known bool) (queue, added bool, err error) {
	switch {
	case !known:
		if _, err := ix.st.UpsertDocument(ctx, store.Document{
			Path: path, CollectionID: collectionID, Size: info.Size(), ModTime: info.ModTime().Unix(),
			Format: ingest.Format(path), Status: store.StatusPending,
		}); err != nil {
			return false, false, err
		}
		return true, true, nil
	case doc.Status == store.StatusPending || doc.Status == store.StatusRunning:
		return true, false, nil
	case doc.Status == store.StatusOCR && ocr.Available():
		return true, false, nil // marked "needs OCR" before; this system can read it now
	case doc.Size != info.Size() || doc.ModTime != info.ModTime().Unix():
		h, err := ingest.HashFile(path)
		if err == nil && h == doc.Hash && doc.Status == store.StatusOK {
			_ = ix.st.TouchDocument(ctx, doc.ID, info.Size(), info.ModTime().Unix())
			return false, false, nil
		}
		return true, false, nil
	}
	return false, false, nil
}

// ---- Watching ----

// Watch reports file changes in the collections' folders to Changed until
// ctx ends. Without it (or if it fails) the periodic scan still catches
// every change, only later.
func (ix *Indexer) Watch(ctx context.Context) error {
	opts := watcher.DefaultOptions
	opts.SkipDir = func(name string) bool { return ingest.SkipDir(name) || ix.excluded(name) }
	w, err := watcher.New(opts, func(b watcher.Batch) {
		if ctx.Err() != nil {
			return
		}
		var err error
		if b.Rescan {
			slog.Info("watcher lost events, scanning all folders")
			err = ix.ScanAll(ctx)
		} else {
			err = ix.Changed(ctx, b.Paths)
		}
		if err != nil && ctx.Err() == nil {
			slog.Warn("handling file changes failed", "err", err)
		}
	})
	if err != nil {
		return err
	}
	ix.mu.Lock()
	ix.watch = w
	ix.mu.Unlock()
	ix.RefreshWatch(ctx)
	<-ctx.Done()
	ix.mu.Lock()
	ix.watch = nil
	ix.mu.Unlock()
	return w.Close()
}

// RefreshWatch points the watcher at the current collection folders, e.g.
// after a collection was added or removed.
func (ix *Indexer) RefreshWatch(ctx context.Context) {
	ix.mu.Lock()
	w := ix.watch
	ix.mu.Unlock()
	if w == nil {
		return
	}
	folders, err := ix.st.AllFolders(ctx)
	if err != nil {
		slog.Warn("watcher: listing folders failed", "err", err)
		return
	}
	roots := make([]string, 0, len(folders))
	for _, f := range folders {
		roots = append(roots, f.Path)
	}
	if err := w.SetRoots(roots); err != nil {
		slog.Warn("watcher: some folders are not watched; the periodic scan covers them", "err", err)
	}
}

// Changed handles paths the watcher reported: changed or new files go to
// the front of the queue, deleted files and folders leave the index, and a
// new or moved-in folder has its collection scanned.
func (ix *Indexer) Changed(ctx context.Context, paths []string) error {
	rescan, err := ix.changed(ctx, paths)
	if err != nil {
		return err
	}
	if len(rescan) == 0 {
		return nil
	}
	colls, err := ix.st.Collections(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range colls {
		if rescan[c.ID] {
			errs = append(errs, ix.ScanCollection(ctx, c))
		}
	}
	return errors.Join(errs...)
}

func (ix *Indexer) changed(ctx context.Context, reported []string) (rescan map[string]bool, err error) {
	ix.scanning.Lock()
	defer ix.scanning.Unlock()
	folders, err := ix.st.AllFolders(ctx)
	if err != nil {
		return nil, err
	}
	rescan = map[string]bool{}
	todo := map[string][]string{}
	changed := false
	for _, p := range reported {
		root, collID := "", ""
		for _, f := range folders {
			if paths.Within(p, f.Path) && len(f.Path) > len(root) {
				root, collID = f.Path, f.CollectionID
			}
		}
		if root == "" || ix.skipped(root, p) {
			continue
		}
		info, err := os.Stat(p)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) || !reachable(root) {
				continue
			}
			// Gone: the document itself, or everything below a removed folder.
			n, err := ix.removeUnder(ctx, collID, p)
			if err != nil {
				return nil, err
			}
			changed = changed || n > 0
			continue
		}
		if info.IsDir() {
			rescan[collID] = true
			continue
		}
		if !ingest.Supported(p) || info.Size() > ingest.MaxFileSize {
			continue
		}
		doc, known, err := ix.st.DocumentByPath(ctx, p)
		if err != nil {
			return nil, err
		}
		queue, added, err := ix.check(ctx, p, info, collID, doc, known)
		if err != nil {
			return nil, err
		}
		changed = changed || added
		if queue {
			todo[collID] = append(todo[collID], p)
		}
	}
	if changed && ix.onChange != nil {
		ix.onChange()
	}
	for collID, ps := range todo {
		ix.Enqueue(ps, collID, true)
	}
	return rescan, nil
}

// skipped reports whether p, below root, lies in a skipped or excluded
// folder or is a skipped or excluded file.
func (ix *Indexer) skipped(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "." {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for i, name := range parts {
		last := i == len(parts)-1
		switch {
		case ix.excluded(name):
			return true
		case !last && ingest.SkipDir(name):
			return true
		case last && ingest.SkipFile(name): // also hidden folders, which start with "."
			return true
		}
	}
	return false
}

// removeUnder deletes the document at p or, for a removed folder, every
// document below it.
func (ix *Indexer) removeUnder(ctx context.Context, collectionID, p string) (int, error) {
	docs, err := ix.st.Documents(ctx, collectionID, "")
	if err != nil {
		return 0, err
	}
	prefix := p + string(filepath.Separator)
	n := 0
	for _, d := range docs {
		if d.Path == p || strings.HasPrefix(d.Path, prefix) {
			if err := ix.st.DeleteDocument(ctx, d.ID); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// process indexes one file and records the outcome on its document row.
func (ix *Indexer) process(ctx context.Context, j job) {
	ix.emit()
	info, err := os.Stat(j.path)
	if err != nil {
		if d, ok, _ := ix.st.DocumentByPath(ctx, j.path); ok {
			_ = ix.st.DeleteDocument(ctx, d.ID)
		}
		return
	}
	id, err := ix.st.UpsertDocument(ctx, store.Document{
		Path: j.path, CollectionID: j.collectionID, Size: info.Size(), ModTime: info.ModTime().Unix(),
		Format: ingest.Format(j.path), Status: store.StatusRunning,
	})
	if err != nil {
		slog.Error("index: upsert failed", "path", j.path, "err", err)
		return
	}
	if ix.onChange != nil {
		ix.onChange()
	}

	hash, err := ingest.HashFile(j.path)
	if err != nil {
		_ = ix.st.SetDocumentState(ctx, id, store.StatusError, NoteUnreadable, "")
		return
	}
	res, err := ix.flow.Run(ctx, fileInput{Path: j.path, DocumentID: id, CollectionID: j.collectionID})
	switch {
	case err == nil && res.OCR:
		_ = ix.st.SetDocumentState(ctx, id, store.StatusOCR, NoteNeedsOCR, "")
		return
	case err != nil && (ctx.Err() != nil || isUnreachable(err)):
		// Leave it pending; the next scan retries.
		_ = ix.st.SetDocumentState(ctx, id, store.StatusPending, NoteEmbeddingUnreachable, "")
		return
	case err != nil:
		_ = ix.st.SetDocumentState(ctx, id, store.StatusError, describe(err), "")
		return
	}
	n := res.Chunks
	note := ""
	switch {
	case n == 0:
		note = NoteNoText
	case res.OCRed:
		note = NoteOCRRead
	}
	_ = ix.st.SetDocumentState(ctx, id, store.StatusOK, note, hash)
	slog.Debug("indexed", "path", j.path, "chunks", n)
}

func isUnreachable(err error) bool {
	s := err.Error()
	return strings.Contains(s, "connection refused") || strings.Contains(s, "no such host") || strings.Contains(s, "deadline exceeded")
}

// Document notes are stored as codes ("@…") so the UI can show them in its
// language; anything else is a raw error message.
const (
	NoteUnreadable           = "@unreadable"
	NoteNeedsOCR             = "@ocr"
	NoteEmbeddingUnreachable = "@embedding-unreachable"
	NoteNoText               = "@no-text"
	NoteOCRRead              = "@ocr-read" // indexed from text recognition
	NoteEncrypted            = "@encrypted"
	NoteCorrupt              = "@corrupt"
)

func describe(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(strings.ToLower(s), "encrypt") || strings.Contains(strings.ToLower(s), "password"):
		return NoteEncrypted
	case strings.Contains(s, "not a PDF") || strings.Contains(s, "invalid header") || strings.Contains(s, "zip: not a valid"):
		return NoteCorrupt
	case len(s) > 140:
		return s[:140] + "…"
	}
	return s
}
