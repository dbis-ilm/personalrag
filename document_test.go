package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/dbis-ilm/personalrag/internal/store"
)

// TestDocumentMiddleware checks the route the source panel loads documents
// from: indexed files only, always as an inert download, other paths pass.
func TestDocumentMiddleware(t *testing.T) {
	s := startService(t)
	dir := t.TempDir()
	indexed := filepath.Join(dir, "page.html")
	secret := filepath.Join(dir, "secret.txt")
	os.WriteFile(indexed, []byte("<script>alert(1)</script>"), 0o644)
	os.WriteFile(secret, []byte("not indexed"), 0o644)

	col, err := s.AddFolderPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.current()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.st.UpsertDocument(s.appCtx, store.Document{Path: indexed, CollectionID: col.ID, Format: "html", Status: "indexed"}); err != nil {
		t.Fatal(err)
	}

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := s.documentMiddleware(next)
	get := func(method, target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
		return rec
	}
	doc := func(p string) string { return documentPath + "?path=" + url.QueryEscape(p) }

	rec := get("GET", doc(indexed))
	if rec.Code != http.StatusOK || rec.Body.String() != "<script>alert(1)</script>" {
		t.Fatalf("indexed file: %d %q", rec.Code, rec.Body.String())
	}
	for k, want := range map[string]string{
		"Content-Type":            "application/octet-stream",
		"Content-Disposition":     "attachment",
		"Content-Security-Policy": "sandbox",
		"X-Content-Type-Options":  "nosniff",
	} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	for name, target := range map[string]string{
		"not indexed":  doc(secret),
		"missing path": documentPath,
		"traversal":    doc(filepath.Join(dir, "..", filepath.Base(dir), "secret.txt")),
		"directory":    doc(dir),
	} {
		if rec := get("GET", target); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", name, rec.Code)
		}
	}
	if rec := get("POST", doc(indexed)); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", rec.Code)
	}
	if rec := get("GET", "/index.html"); rec.Code != http.StatusTeapot {
		t.Errorf("other paths must reach the asset server, got %d", rec.Code)
	}
}
