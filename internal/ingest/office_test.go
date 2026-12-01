package ingest

import (
	"archive/zip"
	"context"
	stdhtml "html"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/dbis-ilm/askyourdocs"
)

func writeZip(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for n, body := range files {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return p
}

func texts(paras []askyourdocs.Paragraph) []string {
	var out []string
	for _, p := range paras {
		out = append(out, p.Text)
	}
	return out
}

func extractBoth(t *testing.T, path string) ([]askyourdocs.Paragraph, string) {
	t.Helper()
	if !Supported(path) || !RendersHTML(path) {
		t.Fatalf("%s not supported", path)
	}
	paras, _, err := Extract(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	html, err := RenderHTML(path)
	if err != nil {
		t.Fatal(err)
	}
	return paras, html
}

// visible returns the comparable text of the HTML view, as the source panel
// matches it: tags dropped, letters and digits only.
func visible(html string) string {
	var sb strings.Builder
	in := false
	for _, r := range html {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
		case !in:
			sb.WriteRune(r)
		}
	}
	return alnum(stdhtml.UnescapeString(sb.String()))
}

func alnum(s string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// Every paragraph must appear, in order, in the HTML view; that is what lets
// the source panel highlight a cited passage.
func checkViewHoldsParagraphs(t *testing.T, paras []askyourdocs.Paragraph, html string) {
	t.Helper()
	view := visible(html)
	at := 0
	for _, p := range paras {
		want := alnum(p.Text)
		i := strings.Index(view[at:], want)
		if i < 0 {
			t.Fatalf("paragraph %q not found in view after offset %d", p.Text, at)
		}
		at += i + len(want)
	}
}

const (
	nsP = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"`
	nsR = `xmlns="http://schemas.openxmlformats.org/package/2006/relationships"`
)

func slide(shapes string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><p:sld ` + nsP + `><p:cSld><p:spTree>` + shapes + `</p:spTree></p:cSld></p:sld>`
}

func sp(ph, body string) string {
	nv := `<p:nvSpPr><p:cNvPr id="2" name="x"/><p:cNvSpPr/><p:nvPr>` + ph + `</p:nvPr></p:nvSpPr>`
	return `<p:sp>` + nv + `<p:txBody><a:bodyPr/>` + body + `</p:txBody></p:sp>`
}

func ap(text string, extra string) string {
	return `<a:p>` + extra + `<a:r><a:t>` + text + `</a:t></a:r></a:p>`
}

func TestPPTX(t *testing.T) {
	p := writeZip(t, "deck.pptx", map[string]string{
		"ppt/presentation.xml": `<p:presentation ` + nsP + `><p:sldIdLst><p:sldId id="256" r:id="rId7"/><p:sldId id="257" r:id="rId3"/></p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels": `<Relationships ` + nsR + `>
			<Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide2.xml"/>
			<Relationship Id="rId7" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/>
			<Relationship Id="rId9" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="https://example.com" TargetMode="External"/>
		</Relationships>`,
		"ppt/slides/slide1.xml": slide(
			sp(`<p:ph type="title"/>`, ap("Quarterly results", "")) +
				sp(`<p:ph idx="1"/>`, ap("Revenue grew", "")+ap("in all regions", `<a:pPr lvl="1"/>`)+ap("Footnote &lt;script&gt;x&lt;/script&gt;", `<a:pPr><a:buNone/></a:pPr>`)) +
				`<p:graphicFrame><a:graphic><a:graphicData><a:tbl><a:tr><a:tc><a:txBody>` + ap("Region", "") + `</a:txBody></a:tc><a:tc><a:txBody>` + ap("Sales", "") + `</a:txBody></a:tc></a:tr>` +
				`<a:tr><a:tc><a:txBody>` + ap("North", "") + `</a:txBody></a:tc><a:tc><a:txBody>` + ap("12", "") + `</a:txBody></a:tc></a:tr></a:tbl></a:graphicData></a:graphic></p:graphicFrame>`),
		"ppt/slides/_rels/slide1.xml.rels": `<Relationships ` + nsR + `><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/notesSlide" Target="../notesSlides/notesSlide1.xml"/></Relationships>`,
		"ppt/notesSlides/notesSlide1.xml":  `<p:notes ` + nsP + `><p:cSld><p:spTree>` + sp(`<p:ph type="sldNum"/>`, ap("1", "")) + sp(`<p:ph type="body" idx="1"/>`, ap("Mention the new office", "")) + `</p:spTree></p:cSld></p:notes>`,
		"ppt/slides/slide2.xml":            slide(sp(`<p:ph type="ctrTitle"/>`, ap("Outlook", "")) + sp(``, ap("Text box", ""))),
	})
	paras, html := extractBoth(t, p)
	want := []string{"Quarterly results", "Revenue grew", "in all regions", "Footnote <script>x</script>", "Region · Sales", "North · 12", "Mention the new office", "Outlook", "Text box"}
	if got := texts(paras); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("paragraphs:\n got %q\nwant %q", got, want)
	}
	if !paras[0].Heading || paras[0].PageNum != 1 || paras[7].PageNum != 2 || !paras[7].Heading {
		t.Fatalf("headings/slides wrong: %+v", paras)
	}
	if paras[1].Breadcrumb != "Quarterly results" || paras[8].Breadcrumb != "Outlook" {
		t.Fatalf("breadcrumbs: %q %q", paras[1].Breadcrumb, paras[8].Breadcrumb)
	}
	for _, s := range []string{`<section class="slide" data-slide="1">`, `<h1>Quarterly results</h1>`, `<li class="lvl1">in all regions</li>`, `<aside class="slide-notes"><p>Mention the new office</p></aside>`, `&lt;script&gt;`} {
		if !strings.Contains(html, s) {
			t.Errorf("html lacks %s:\n%s", s, html)
		}
	}
	if strings.Contains(html, "<script>") {
		t.Fatal("document text not escaped")
	}
	checkViewHoldsParagraphs(t, paras, html)
	if chunks := askyourdocs.BuildChunks(paras, 1200, 150); len(chunks) == 0 || chunks[0].Pages == "" {
		t.Fatalf("chunks without slide numbers: %+v", chunks)
	}
}

func TestODT(t *testing.T) {
	ns := `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0"`
	p := writeZip(t, "brief.odt", map[string]string{
		"mimetype": "application/vnd.oasis.opendocument.text",
		"content.xml": `<?xml version="1.0" encoding="UTF-8"?><office:document-content ` + ns + `>
			<office:automatic-styles><style:style style:name="P7" style:family="paragraph" style:parent-style-name="Heading_20_2"/><text:p>style junk</text:p></office:automatic-styles>
			<office:body><office:text>
				<text:sequence-decls><text:sequence-decl text:name="Table"/></text:sequence-decls>
				<text:h text:outline-level="1">Mietvertrag</text:h>
				<text:p>Die <text:span>Kündigung</text:span> erfolgt<text:s text:c="3"/>schriftlich.<text:note><text:note-body><text:p>Fußnote</text:p></text:note-body></text:note></text:p>
				<text:h text:outline-level="2">Fristen</text:h>
				<text:list><text:list-item><text:p>Drei Monate</text:p><text:list><text:list-item><text:p>zum Monatsende</text:p></text:list-item></text:list></text:list-item></text:list>
				<table:table><table:table-column/>
					<table:table-row><table:table-cell><text:p>Miete</text:p></table:table-cell><table:table-cell><text:p>800 €</text:p></table:table-cell><table:table-cell table:number-columns-repeated="1000"/></table:table-row>
					<table:table-row table:number-rows-repeated="5000"><table:table-cell table:number-columns-repeated="1024"/></table:table-row>
				</table:table>
				<text:p text:style-name="P7">Anhang</text:p>
				<text:p text:style-name="Heading_20_3">Hinweise</text:p>
				<text:p>Ende</text:p>
			</office:text></office:body></office:document-content>`,
	})
	paras, html := extractBoth(t, p)
	want := []string{"Mietvertrag", "Die Kündigung erfolgt schriftlich.", "Fristen", "Drei Monate", "zum Monatsende", "Miete · 800 €", "Anhang", "Hinweise", "Ende"}
	if got := texts(paras); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("paragraphs:\n got %q\nwant %q", got, want)
	}
	if !paras[6].Heading || !paras[7].Heading || paras[8].Breadcrumb != "Mietvertrag > Anhang > Hinweise" {
		t.Fatalf("style headings: %+v", paras[6:])
	}
	if paras[3].Breadcrumb != "Mietvertrag > Fristen" {
		t.Fatalf("breadcrumb: %q", paras[3].Breadcrumb)
	}
	for _, s := range []string{`<h1>Mietvertrag</h1>`, `<h2>Fristen</h2>`, `<ul><li class="lvl0">Drei Monate</li><li class="lvl1">zum Monatsende</li></ul>`, `<tr><td>Miete</td><td>800 €</td></tr>`} {
		if !strings.Contains(html, s) {
			t.Errorf("html lacks %s:\n%s", s, html)
		}
	}
	if strings.Contains(html, "Fußnote") || strings.Contains(html, "style junk") || len(html) > 2000 {
		t.Fatalf("unexpected content or size %d:\n%s", len(html), html)
	}
	checkViewHoldsParagraphs(t, paras, html)
}

func TestOfficeBroken(t *testing.T) {
	p := filepath.Join(t.TempDir(), "kaputt.xlsx")
	os.WriteFile(p, []byte("not a zip"), 0o644)
	if _, _, err := Extract(context.Background(), p); err == nil {
		t.Fatal("broken file accepted")
	}
	p = writeZip(t, "empty.pptx", map[string]string{"ppt/presentation.xml": `<p:presentation ` + nsP + `/>`})
	if _, _, err := Extract(context.Background(), p); err == nil || !strings.Contains(err.Error(), "presentation.xml.rels") {
		t.Fatalf("missing rels: %v", err)
	}
}

