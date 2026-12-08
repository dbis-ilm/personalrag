package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/firebase/genkit/go/ai"

	"github.com/dbis-ilm/personalrag/internal/testutil"
)

func openTest(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index.db")
	s, err := Open(path, testutil.FakeEmbedder{}, "fake", testutil.FakeDim)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func addDoc(t *testing.T, s *Store, coll, path string, texts ...string) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := s.UpsertDocument(ctx, Document{Path: path, CollectionID: coll, Status: StatusRunning, Format: "Text"})
	if err != nil {
		t.Fatal(err)
	}
	var docs []*ai.Document
	for _, txt := range texts {
		docs = append(docs, ai.DocumentFromText(txt, map[string]any{
			MetaDocumentID: id, MetaCollectionID: coll, MetaParentText: "Kontext: " + txt, MetaPages: "1", MetaPath: path,
		}))
	}
	if err := s.Index(ctx, docs); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDocumentState(ctx, id, StatusOK, "", "h"); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestIndexRetrieveDelete(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	for _, c := range []Collection{{ID: "a", Name: "A", Color: "#000", Folders: []string{"/docs/a"}}, {ID: "b", Name: "B", Color: "#111"}} {
		if err := s.CreateCollection(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	miet := addDoc(t, s, "a", "/docs/a/miet.txt", "Die Kündigungsfrist beträgt drei Monate zum Monatsende", "Die Miete ist monatlich im Voraus zu zahlen")
	addDoc(t, s, "b", "/docs/b/zahn.txt", "Der Selbstbehalt der Zahnzusatzversicherung beträgt zwanzig Prozent")

	hits, err := s.Retrieve(ctx, "Kündigungsfrist drei Monate", 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || !strings.Contains(hits[0].Text, "Kündigungsfrist") {
		t.Fatalf("vector search: got %+v", hits)
	}
	if hits[0].ParentText == "" || hits[0].Path != "/docs/a/miet.txt" || hits[0].Pages != "1" {
		t.Fatalf("hit fields not populated: %+v", hits[0])
	}

	hits, err = s.Retrieve(ctx, "Selbstbehalt", 5, "a")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if h.CollectionID != "a" {
			t.Fatalf("collection filter leaked %+v", h)
		}
	}

	// Prefix match: "kündigung" finds "Kündigungsfrist"; diacritics folded.
	kw, err := s.KeywordSearch(ctx, "Wann ist die Kundigung möglich?", 5, "", GermanStopWords)
	if err != nil {
		t.Fatal(err)
	}
	if len(kw) != 1 || !strings.Contains(kw[0].Text, "Kündigungsfrist") {
		t.Fatalf("keyword search: got %+v", kw)
	}

	// Share of the documents with a word: 1 of 2 overall, none of the
	// collection b for a word of collection a, and 0 for a word nobody uses.
	for _, c := range []struct {
		word, coll string
		want       float64
	}{{"Kündigung", "", 0.5}, {"Kundigung", "a", 1}, {"Kündigung", "b", 0}, {"Firmenwagen", "", 0}} {
		if got, err := s.KeywordDocShare(ctx, c.word, c.coll); err != nil || got != c.want {
			t.Errorf("KeywordDocShare(%q, %q) = %v, %v; want %v", c.word, c.coll, got, err, c.want)
		}
	}

	if coll, ok, _ := s.CollectionForPath(ctx, "/docs/a/sub/x.pdf"); !ok || coll != "a" {
		t.Fatalf("CollectionForPath = %q %v", coll, ok)
	}

	n, err := s.DeleteByURL(ctx, "/docs/a/miet.txt")
	if err != nil || n != 2 {
		t.Fatalf("DeleteByURL = %d, %v", n, err)
	}
	if kw, _ := s.KeywordSearch(ctx, "Kündigungsfrist", 5, "", nil); len(kw) != 0 {
		t.Fatalf("fts rows left after delete: %+v", kw)
	}
	if hits, _ := s.Retrieve(ctx, "Kündigungsfrist", 5, "a"); len(hits) != 0 {
		t.Fatalf("vectors left after delete: %+v", hits)
	}
	if d, _ := s.DocumentByID(ctx, miet); d.Chunks != 0 {
		t.Fatalf("chunk count not reset: %d", d.Chunks)
	}

	colls, err := s.Collections(ctx)
	if err != nil || len(colls) != 2 || colls[0].DocCount != 1 || len(colls[0].Folders) != 1 {
		t.Fatalf("Collections = %+v, %v", colls, err)
	}
	if err := s.DeleteCollection(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if docs, _ := s.Documents(ctx, "", ""); len(docs) != 1 {
		t.Fatalf("documents after DeleteCollection: %d", len(docs))
	}
}

func TestEmbeddingMismatch(t *testing.T) {
	s, path := openTest(t)
	s.Close()
	s2, err := Open(path, testutil.FakeEmbedder{}, "other", testutil.FakeDim)
	if !errors.Is(err, ErrEmbeddingMismatch) {
		t.Fatalf("want ErrEmbeddingMismatch, got %v", err)
	}
	defer s2.Close()
	if err := s2.ResetVectors(); err != nil {
		t.Fatal(err)
	}
	s2.Close()
	s3, err := Open(path, testutil.FakeEmbedder{}, "other", testutil.FakeDim)
	if err != nil {
		t.Fatalf("after reset: %v", err)
	}
	s3.Close()
}

func TestFTSQuery(t *testing.T) {
	got := FTSQuery(`Wo steht "drei Monate" zur Kündigung?`, GermanStopWords)
	want := `"drei monate" OR "drei"* OR "monate"* OR "kündigung"*`
	if got != want {
		t.Fatalf("FTSQuery = %s, want %s", got, want)
	}
}

// Migration 4 queues indexed PDFs again (new column-aware text) and drops
// their cached extract results; other documents are left alone.
func TestReindexPDFsMigration(t *testing.T) {
	ctx := context.Background()
	st, path := openTest(t)
	if err := st.CreateCollection(ctx, Collection{ID: "c", Name: "C", Color: "#000", Folders: []string{t.TempDir()}}); err != nil {
		t.Fatal(err)
	}
	pdf, _ := st.UpsertDocument(ctx, Document{Path: "/x/a.pdf", CollectionID: "c", Format: "PDF", Status: StatusPending})
	md, _ := st.UpsertDocument(ctx, Document{Path: "/x/b.md", CollectionID: "c", Format: "Markdown", Status: StatusPending})
	scan, _ := st.UpsertDocument(ctx, Document{Path: "/x/s.pdf", CollectionID: "c", Format: "PDF", Status: StatusPending})
	st.SetDocumentState(ctx, pdf, StatusOK, "", "h1")
	st.SetDocumentState(ctx, md, StatusOK, "", "h2")
	st.SetDocumentState(ctx, scan, StatusOCR, "@ocr", "")
	st.PutExtract(ctx, "k-pdf", pdf, "Anna")
	st.PutExtract(ctx, "k-md", md, "Bert")
	// Pretend the database was written before migration 4.
	if _, err := st.DB().ExecContext(ctx, `UPDATE schema_versions SET version = 3 WHERE component = 'index'`); err != nil {
		t.Fatal(err)
	}
	st.Close()

	st, err := Open(path, testutil.FakeEmbedder{}, "fake", testutil.FakeDim)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	status := func(id int64) string {
		d, err := st.DocumentByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return d.Status
	}
	if status(pdf) != StatusPending || status(md) != StatusOK || status(scan) != StatusOCR {
		t.Fatalf("statuses after migration: pdf %s, md %s, scan %s", status(pdf), status(md), status(scan))
	}
	if _, ok, _ := st.CachedExtract(ctx, "k-pdf"); ok {
		t.Error("extract cache of the PDF kept")
	}
	if _, ok, _ := st.CachedExtract(ctx, "k-md"); !ok {
		t.Error("extract cache of other documents dropped")
	}
}

func TestCollectionInstructions(t *testing.T) {
	ctx := context.Background()
	st, _ := openTest(t)
	if err := st.CreateCollection(ctx, Collection{ID: "p", Name: "Protokolle", Color: "#000", Folders: []string{t.TempDir()}, Instructions: "Kurz."}); err != nil {
		t.Fatal(err)
	}
	if got := st.CollectionInstructions(ctx, "p"); got != "Kurz." {
		t.Fatalf("created: %q", got)
	}
	if err := st.SetCollectionInstructions(ctx, "p", "„Senat“ meint den Akademischen Senat."); err != nil {
		t.Fatal(err)
	}
	colls, _ := st.Collections(ctx)
	if len(colls) != 1 || colls[0].Instructions != "„Senat“ meint den Akademischen Senat." {
		t.Fatalf("collections: %+v", colls)
	}
	if st.SetCollectionInstructions(ctx, "x", "y") == nil {
		t.Error("unknown collection accepted")
	}
	if st.CollectionInstructions(ctx, "x") != "" || st.CollectionInstructions(ctx, "") != "" {
		t.Error("instructions for an unknown collection")
	}
}

func TestSearchOneDocument(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	if err := s.CreateCollection(ctx, Collection{ID: "a", Name: "A", Color: "#000", Folders: []string{"/docs/a"}}); err != nil {
		t.Fatal(err)
	}
	// The other document is closer to the question: a search over everything
	// with k=1 would return its chunk, not the one of the document asked for.
	other := addDoc(t, s, "a", "/docs/a/other.txt", "Die Kündigungsfrist beträgt drei Monate zum Monatsende")
	mine := addDoc(t, s, "a", "/docs/a/mine.txt", "Die Miete ist monatlich im Voraus zu zahlen", "Die Kündigungsfrist beträgt zwei Wochen")

	vec, err := s.RetrieveDocument(ctx, "Kündigungsfrist drei Monate", 5, mine)
	if err != nil {
		t.Fatal(err)
	}
	if len(vec) != 2 {
		t.Fatalf("vector search: want both chunks of the document, got %+v", vec)
	}
	for _, h := range vec {
		if h.DocumentID != mine {
			t.Errorf("vector hit of document %d, want %d", h.DocumentID, mine)
		}
	}
	if vec[0].Score < vec[1].Score {
		t.Errorf("vector hits not ordered by similarity: %+v", vec)
	}
	kw, err := s.KeywordSearchDocument(ctx, "Kündigungsfrist", 5, mine, GermanStopWords)
	if err != nil {
		t.Fatal(err)
	}
	if len(kw) != 1 || kw[0].DocumentID != mine || kw[0].DocumentID == other {
		t.Fatalf("keyword search: got %+v", kw)
	}
}

func TestDocumentDirsAndPages(t *testing.T) {
	ctx := context.Background()
	st, _ := openTest(t)
	if err := st.CreateCollection(ctx, Collection{ID: "c", Name: "C", Color: "#000"}); err != nil {
		t.Fatal(err)
	}
	add := func(path, status string) {
		t.Helper()
		if _, err := st.UpsertDocument(ctx, Document{Path: path, CollectionID: "c", Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	sep := string(filepath.Separator)
	p := func(parts ...string) string { return sep + strings.Join(parts, sep) }
	for i := 0; i < 45; i++ {
		add(p("m", "inbox", fmt.Sprintf("%03d.emlx", i)), StatusOK)
	}
	add(p("m", "inbox", "sub", "deep.emlx"), StatusOK) // below inbox, not in it
	add(p("m", "inboxx", "Ä.txt"), StatusError)        // sibling sharing the prefix
	add(p("m", "a.txt"), StatusOK)

	dirs, err := st.DocumentDirs(ctx, DocFilter{})
	if err != nil {
		t.Fatal(err)
	}
	want := []DirCount{{p("m"), 1}, {p("m", "inbox"), 45}, {p("m", "inbox", "sub"), 1}, {p("m", "inboxx"), 1}}
	if !reflect.DeepEqual(dirs, want) {
		t.Fatalf("dirs = %v, want %v", dirs, want)
	}

	page := func(dir string, f DocFilter, off, limit int) []Document {
		t.Helper()
		d, err := st.DocumentsIn(ctx, dir, f, off, limit)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := page(p("m", "inbox"), DocFilter{}, 0, 20); len(d) != 20 || d[0].Path != p("m", "inbox", "000.emlx") {
		t.Fatalf("first page: %d docs, first %q", len(d), d[0].Path)
	}
	if d := page(p("m", "inbox"), DocFilter{}, 40, 20); len(d) != 5 || d[4].Path != p("m", "inbox", "044.emlx") {
		t.Fatalf("last page: %d docs", len(d))
	}
	if d := page(p("m", "inboxx"), DocFilter{}, 0, 20); len(d) != 1 {
		t.Fatalf("non-ASCII sibling folder: %d docs", len(d))
	}
	if d := page(p("m"), DocFilter{}, 0, 20); len(d) != 1 || d[0].Path != p("m", "a.txt") {
		t.Fatalf("parent folder holds only its own files, got %v", d)
	}

	if d, _ := st.DocumentDirs(ctx, DocFilter{Status: StatusError}); len(d) != 1 || d[0].Dir != p("m", "inboxx") {
		t.Fatalf("status filter: %v", d)
	}
	if d, _ := st.DocumentDirs(ctx, DocFilter{Query: "DEEP"}); len(d) != 1 || d[0].Dir != p("m", "inbox", "sub") {
		t.Fatalf("query filter: %v", d)
	}
	if d := page(p("m", "inbox"), DocFilter{Query: "04"}, 0, 20); len(d) != 6 { // 004, 040-044
		t.Fatalf("query filter in page: %d docs", len(d))
	}

	counts, err := st.DocumentCounts(ctx)
	if err != nil || counts[StatusOK] != 47 || counts[StatusError] != 1 {
		t.Fatalf("counts = %v, %v", counts, err)
	}
}
