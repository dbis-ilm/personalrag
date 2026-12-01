package ingest

import (
	"context"
	"strings"
	"testing"
)

const sheetNS = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`

func TestSpreadsheetXLSX(t *testing.T) {
	rel := "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	p := writeZip(t, "book.xlsx", map[string]string{
		"xl/workbook.xml": `<workbook ` + sheetNS + `><sheets><sheet name="People" sheetId="1" r:id="rId1"/><sheet name="Secret" sheetId="2" state="hidden" r:id="rId2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships ` + nsR + `>
			<Relationship Id="rId1" Type="` + rel + `worksheet" Target="worksheets/sheet1.xml"/>
			<Relationship Id="rId2" Type="` + rel + `worksheet" Target="/xl/worksheets/sheet2.xml"/>
		</Relationships>`,
		"xl/worksheets/sheet1.xml": `<worksheet ` + sheetNS + `><cols><col min="3" max="3" hidden="1"/></cols><sheetData>
			<row r="1"><c r="A1" t="inlineStr"><is><t>Name</t></is></c><c r="B1" t="inlineStr"><is><t>City</t></is></c><c r="C1" t="inlineStr"><is><t>Salary</t></is></c></row>
			<row r="2"><c r="A2" t="inlineStr"><is><t>Tom &amp; Jerry</t></is></c><c r="B2" t="inlineStr"><is><t>Köln</t></is></c><c r="C2"><v>99999</v></c></row>
			<row r="3"><c r="A3" t="inlineStr"><is><t>Ada</t></is></c><c r="B3" t="inlineStr"><is><t>Bonn</t></is></c><c r="C3"><v>88888</v></c></row>
		</sheetData></worksheet>`,
		"xl/worksheets/sheet2.xml": `<worksheet ` + sheetNS + `><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>hidden</t></is></c></row></sheetData></worksheet>`,
	})
	paras, html := extractBoth(t, p)
	all := strings.Join(texts(paras), "\n")
	for _, want := range []string{"People!A1:B3 > Columns: Name | City", "Tom & Jerry | Köln\nAda | Bonn"} {
		if !strings.Contains(all, want) {
			t.Errorf("index text lacks %q:\n%s", want, all)
		}
	}
	for _, want := range []string{`<h1>People</h1>`, `<tr data-row="2"><td>Tom &amp; Jerry</td><td>Köln</td></tr>`, `<tr data-row="3">`} {
		if !strings.Contains(html, want) {
			t.Errorf("view lacks %s:\n%s", want, html)
		}
	}
	for _, leak := range []string{"hidden", "Secret", "99999", "Salary"} {
		if strings.Contains(all, leak) || strings.Contains(html, leak) {
			t.Errorf("%q must be in neither index nor view", leak)
		}
	}
	// The source panel finds a cited row group in the view.
	view := visible(html)
	for _, para := range paras {
		if !para.Heading && para.PageNum > 0 && !strings.Contains(view, alnum(para.Text)) {
			t.Errorf("row paragraph %q not in view", para.Text)
		}
	}
}

func TestSpreadsheetODS(t *testing.T) {
	p := writeZip(t, "t.ods", map[string]string{"content.xml": `<office:document-content xmlns:office="o" xmlns:table="t" xmlns:text="x"><office:body><office:spreadsheet>
		<table:table table:name="Teilnehmer">
		<table:table-row><table:table-cell office:value-type="string"><text:p>Name</text:p></table:table-cell><table:table-cell office:value-type="string"><text:p>Datum</text:p></table:table-cell></table:table-row>
		<table:table-row><table:table-cell office:value-type="string"><text:p>Anna</text:p></table:table-cell><table:table-cell office:value-type="date" office:date-value="2026-05-03"/></table:table-row>
		</table:table></office:spreadsheet></office:body></office:document-content>`})
	paras, html := extractBoth(t, p)
	if !strings.Contains(strings.Join(texts(paras), "\n"), "Anna | 2026-05-03") {
		t.Errorf("paragraphs: %q", texts(paras))
	}
	if !strings.Contains(html, `<tr data-row="2"><td>Anna</td><td>2026-05-03</td></tr>`) {
		t.Errorf("view: %s", html)
	}
	if _, _, err := Extract(context.Background(), p); err != nil {
		t.Fatal(err)
	}
}
