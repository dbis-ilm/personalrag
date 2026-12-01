package main

import (
	"archive/zip"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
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
	// Office formats come as an HTML view on request; others do not.
	sheet := filepath.Join(dir, "book.xlsx")
	writeXLSX(t, sheet, `<b onclick="x">Q3</b>`)
	if _, err := c.st.UpsertDocument(s.appCtx, store.Document{Path: sheet, CollectionID: col.ID, Format: "xlsx", Status: "indexed"}); err != nil {
		t.Fatal(err)
	}
	rec = get("GET", doc(sheet)+"&as=html")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<td>&lt;b onclick=&#34;x&#34;&gt;Q3&lt;/b&gt;</td>") ||
		rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("xlsx view: %d %s %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if rec := get("GET", doc(indexed)+"&as=html"); rec.Code != http.StatusNotFound {
		t.Errorf("html view of a non-office file: %d", rec.Code)
	}
	// The extracted text works for every format; it is plain text, not markup.
	if rec := get("GET", doc(sheet)+"&as=text"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `<b onclick="x">Q3</b>`) ||
		rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("xlsx text: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get("GET", doc(secret)+"&as=text"); rec.Code != http.StatusNotFound {
		t.Errorf("text of a file outside the index: %d", rec.Code)
	}
	os.WriteFile(sheet, []byte("broken"), 0o644)
	for _, as := range []string{"html", "text"} {
		if rec := get("GET", doc(sheet)+"&as="+as); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("broken xlsx %s: %d", as, rec.Code)
		}
	}

	if rec := get("POST", doc(indexed)); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", rec.Code)
	}
	if rec := get("GET", "/index.html"); rec.Code != http.StatusTeapot {
		t.Errorf("other paths must reach the asset server, got %d", rec.Code)
	}
}

// writeXLSX writes a one-cell workbook.
func writeXLSX(t *testing.T, path, cell string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	ns := `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	for name, body := range map[string]string{
		"xl/workbook.xml":            `<workbook ` + ns + `><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="x/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   `<worksheet ` + ns + `><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>` + html.EscapeString(cell) + `</t></is></c></row></sheetData></worksheet>`,
	} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}
