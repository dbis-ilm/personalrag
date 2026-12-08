package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/firebase/genkit/go/genkit"

	"github.com/dbis-ilm/personalrag/internal/history"
	"github.com/dbis-ilm/personalrag/internal/indexer"
	"github.com/dbis-ilm/personalrag/internal/rag"
	"github.com/dbis-ilm/personalrag/internal/store"
	"github.com/dbis-ilm/personalrag/internal/testutil"
)

// "Ask about this document": a search limited to one document returns only
// its passages, the conversation remembers the document, and a follow-up or
// "show more" stays with it whatever collection the caller names.
func TestSearchOneDocument(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	root := filepath.Join(dir, "Protokolle")
	os.MkdirAll(root, 0o755)
	for i := range 6 {
		text := fmt.Sprintf("# Sitzung %d\n\nTOP %d: Haushalt %d beraten.\n", i, i, 2000+i)
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("sitzung-%d.md", i)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(filepath.Join(dir, "index.db"), testutil.FakeEmbedder{}, "fake", testutil.FakeDim)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	coll := store.Collection{ID: "p", Name: "Protokolle", Color: "#000", Folders: []string{root}}
	if err := st.CreateCollection(ctx, coll); err != nil {
		t.Fatal(err)
	}
	g := genkit.Init(ctx, genkit.WithPromptFS(rag.PromptFS), genkit.WithPromptDir("prompts"))
	ix := indexer.New(g, st, nil, nil)
	go ix.Run(ctx)
	if err := ix.ScanCollection(ctx, coll); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ix.Progress().Active && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	eng, err := rag.New(g, st, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	hist, err := history.New(st.DB(), "")
	if err != nil {
		t.Fatal(err)
	}
	s := &AppService{appCtx: ctx, core: &core{st: st, eng: eng, hist: hist}, searches: map[int64]cachedSearch{}}

	docs, err := s.Documents("")
	if err != nil || len(docs) != 6 {
		t.Fatalf("documents: %d, %v", len(docs), err)
	}
	target := docs[3]
	if target.ID == 0 {
		t.Fatal("Documents does not return ids")
	}

	res, err := s.SearchDocument("", "Haushalt beraten", target.ID, "search", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sources) != 1 || res.Sources[0].DocumentID != target.ID || res.Sources[0].FullPath != target.FullPath {
		t.Fatalf("sources of the document: %+v", res.Sources)
	}
	if all, _ := s.Search("", "Haushalt beraten", "p", "search", false); len(all.Sources) != 6 {
		t.Fatalf("the search over the collection finds %d, want 6", len(all.Sources))
	}

	conv, err := s.Conversation(res.ConversationID)
	if err != nil || conv.DocumentID != target.ID || conv.DocumentName != target.Name || conv.CollectionID != "p" {
		t.Fatalf("conversation: %+v, %v", conv, err)
	}
	list, _ := s.Conversations()
	found := false
	for _, c := range list {
		if c.ID == res.ConversationID {
			found = c.DocumentID == target.ID && c.DocumentName == target.Name
		}
	}
	if !found {
		t.Fatalf("conversation list lacks the document: %+v", list)
	}

	follow, err := s.Search(res.ConversationID, "Haushalt beraten", "", "search", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(follow.Sources) != 1 || follow.Sources[0].DocumentID != target.ID {
		t.Fatalf("follow-up left the document: %+v", follow.Sources)
	}
	if more, err := s.MoreSources(follow.TurnID); err != nil || len(more.Sources) != 0 {
		t.Fatalf("show more left the document: %+v, %v", more, err)
	}

	// A follow-up that refers back is searched together with the earlier
	// question; "fresh" searches it as asked.
	back, err := s.Search(res.ConversationID, "Und was folgt daraus?", "", "search", false)
	if err != nil || back.Standalone == "" {
		t.Fatalf("follow-up was not rewritten: %q, %v", back.Standalone, err)
	}
	fresh, err := s.Search(res.ConversationID, "Und was folgt daraus?", "", "search", true)
	if err != nil || fresh.Standalone != "" {
		t.Fatalf("fresh question was rewritten: %q, %v", fresh.Standalone, err)
	}

	if _, err := s.SearchDocument("", "Haushalt", target.ID+1000, "search", false); err == nil {
		t.Fatal("unknown document accepted")
	}
}
