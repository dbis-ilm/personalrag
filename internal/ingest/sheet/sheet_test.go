package sheet

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dbis-ilm/askyourdocs"
)

// writeZip builds a package from name -> content pairs.
func writeZip(t *testing.T, name string, parts map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for n, c := range parts {
		w, _ := zw.Create(n)
		w.Write([]byte(c))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return p
}

const xlsxWorkbook = `<workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<sheets>
<sheet name="Budget 2026" sheetId="1" r:id="rId1"/>
<sheet name="Intern" sheetId="2" state="hidden" r:id="rId2"/>
</sheets></workbook>`

const xlsxRels = `<Relationships>
<Relationship Id="rId1" Target="worksheets/sheet1.xml"/>
<Relationship Id="rId2" Target="/xl/worksheets/sheet2.xml"/>
</Relationships>`

const xlsxStyles = `<styleSheet>
<numFmts><numFmt numFmtId="164" formatCode="[$-407]dd\.mm\.yyyy"/><numFmt numFmtId="165" formatCode="0.00&quot; days&quot;"/></numFmts>
<cellXfs><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="9"/><xf numFmtId="164"/><xf numFmtId="165"/></cellXfs>
</styleSheet>`

const xlsxShared = `<sst>
<si><t>Name</t></si><si><t>Abteilung</t></si><si><t>Betrag</t></si><si><t>Datum</t></si><si><t>Quote</t></si>
<si><t>Müller</t></si><si><r><t>Ver</t></r><r><t>trieb</t></r><rPh><t>ignored</t></rPh></si><si><t>Budget Vertrieb</t></si><si><t>Geheim</t></si>
</sst>`

const xlsxSheet1 = `<worksheet><cols><col min="6" max="6" hidden="1"/></cols><sheetData>
<row r="1"><c r="A1" t="s"><v>7</v></c></row>
<row r="2"><c r="A2" t="s"><v>0</v></c><c r="B2" t="s"><v>1</v></c><c r="C2" t="s"><v>2</v></c><c r="D2" t="s"><v>3</v></c><c r="E2" t="s"><v>4</v></c><c r="F2" t="s"><v>8</v></c></row>
<row r="3"><c r="A3" t="s"><v>5</v></c><c r="B3" t="s"><v>6</v></c><c r="C3"><v>1200.5000000000002</v></c><c r="D3" s="1"><v>46145</v></c><c r="E3" s="2"><v>0.125</v></c><c r="F3" t="s"><v>8</v></c></row>
<row r="4"><c r="A4" t="inlineStr"><is><t>Schmidt</t></is></c><c r="C4" t="b"><v>1</v></c><c r="D4" s="3"><v>46146.5</v></c><c r="E4" t="e"><v>#DIV/0!</v></c></row>
<row r="6"><c r="A6" t="s"><v>5</v></c></row>
<row r="7" hidden="1"><c r="A7" t="s"><v>8</v></c></row>
</sheetData><mergeCells><mergeCell ref="A1:E1"/></mergeCells></worksheet>`

const xlsxSheet2 = `<worksheet><sheetData><row r="1"><c r="A1" t="s"><v>8</v></c></row></sheetData></worksheet>`

func xlsxFixture(t *testing.T) string {
	return writeZip(t, "b.xlsx", map[string]string{
		"xl/workbook.xml":            xlsxWorkbook,
		"xl/_rels/workbook.xml.rels": xlsxRels,
		"xl/styles.xml":              xlsxStyles,
		"xl/sharedStrings.xml":       xlsxShared,
		"xl/worksheets/sheet1.xml":   xlsxSheet1,
		"xl/worksheets/sheet2.xml":   xlsxSheet2,
	})
}

func TestXLSX(t *testing.T) {
	wb, err := ReadXLSX(xlsxFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(wb.Sheets) != 2 || !wb.Sheets[1].Hidden || wb.Sheets[0].Hidden {
		t.Fatalf("sheets: %+v", wb.Sheets)
	}
	rows := wb.Sheets[0].Rows
	got := func(r, c int) string { return rows[r][c].Value }
	if got(0, 4) != "Budget Vertrieb" { // merge A1:E1 repeated
		t.Errorf("merge not filled: %+v", rows[0])
	}
	if got(2, 1) != "Vertrieb" {
		t.Errorf("rich text: %q", got(2, 1))
	}
	if got(2, 2) != "1200.5" {
		t.Errorf("float noise: %q", got(2, 2))
	}
	if got(2, 3) != "2026-05-03" || rows[2][3].Kind != Date {
		t.Errorf("date: %+v", rows[2][3])
	}
	if got(2, 4) != "12.5%" {
		t.Errorf("percent: %q", got(2, 4))
	}
	if got(3, 0) != "Schmidt" || got(3, 2) != "TRUE" || got(3, 3) != "2026-05-04 12:00:00" {
		t.Errorf("row 4: %+v", rows[3])
	}
	if rows[3][4].Kind != Error {
		t.Errorf("error cell: %+v", rows[3][4])
	}
	for _, r := range rows {
		for _, c := range r {
			if c.Value == "Geheim" {
				t.Errorf("hidden column or row leaked: %+v", r)
			}
		}
	}
}

func TestXLSXParagraphs(t *testing.T) {
	wb, err := ReadXLSX(xlsxFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	paras := wb.Paragraphs()
	var text []string
	for _, p := range paras {
		text = append(text, p.Text)
	}
	all := strings.Join(text, "\n")
	for _, want := range []string{
		"1 sheets: 1 Budget 2026 (",
		"Budget Vertrieb > Budget 2026!A1:E4 > Columns: Name | Abteilung | Betrag | Datum | Quote",
		"Müller | Vertrieb | 1200.5 | 2026-05-03 | 12.5%",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	if strings.Contains(all, "Geheim") || strings.Contains(all, "Intern") {
		t.Errorf("hidden content indexed:\n%s", all)
	}
	for _, p := range paras[1:] {
		if p.PageNum != 1 {
			t.Errorf("page %d for %q", p.PageNum, p.Text)
		}
	}
	chunks := askyourdocs.BuildChunks(paras, 1200, 150)
	if len(chunks) == 0 {
		t.Fatal("no chunks")
	}
	found := false
	for _, c := range chunks {
		if strings.Contains(c.Text, "Müller | Vertrieb") {
			found = true
			if !strings.Contains(c.Text, "Columns: Name | Abteilung") {
				t.Errorf("chunk lacks the column names: %q", c.Text)
			}
		}
	}
	if !found {
		t.Error("no chunk holds the rows")
	}
}

func TestXLSXRejects(t *testing.T) {
	p := filepath.Join(t.TempDir(), "enc.xlsx")
	os.WriteFile(p, []byte("\xd0\xcf\x11\xe0 not a zip"), 0o644)
	if _, err := ReadXLSX(p); err == nil {
		t.Fatal("OLE2 file accepted")
	}
}

const odsContent = `<office:document-content xmlns:office="o" xmlns:table="t" xmlns:text="x" xmlns:style="s">
<office:automatic-styles>
<style:style style:name="ta1"><style:table-properties table:display="true"/></style:style>
<style:style style:name="ta2"><style:table-properties table:display="false"/></style:style>
</office:automatic-styles>
<office:body><office:spreadsheet>
<table:table table:name="Teilnehmer" table:style-name="ta1">
<table:table-column table:number-columns-repeated="2"/><table:table-column table:visibility="collapse"/>
<table:table-row><table:table-cell office:value-type="string"><text:p>Name</text:p></table:table-cell><table:table-cell office:value-type="string"><text:p>Datum</text:p></table:table-cell><table:table-cell office:value-type="string"><text:p>Geheim</text:p></table:table-cell></table:table-row>
<table:table-row><table:table-cell office:value-type="string"><text:p>Anna<text:s text:c="2"/>Lang</text:p></table:table-cell><table:table-cell office:value-type="date" office:date-value="2026-05-03"><text:p>03.05.2026</text:p></table:table-cell><table:table-cell office:value-type="string"><text:p>Geheim</text:p></table:table-cell></table:table-row>
<table:table-row table:number-rows-repeated="2"><table:table-cell office:value-type="float" office:value="3.5"><text:p>3,5</text:p></table:table-cell><table:table-cell office:value-type="percentage" office:value="0.25"/></table:table-row>
<table:table-row table:number-rows-repeated="1048576"><table:table-cell table:number-columns-repeated="16384"/></table:table-row>
</table:table>
<table:table table:name="Alt" table:style-name="ta2"><table:table-row><table:table-cell office:value-type="string"><text:p>Verborgen</text:p></table:table-cell></table:table-row></table:table>
</office:spreadsheet></office:body></office:document-content>`

func TestODS(t *testing.T) {
	p := writeZip(t, "t.ods", map[string]string{"content.xml": odsContent})
	wb, err := ReadODS(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(wb.Sheets) != 2 || wb.Sheets[0].Hidden || !wb.Sheets[1].Hidden {
		t.Fatalf("sheets: %+v", wb.Sheets)
	}
	rows := wb.Sheets[0].Rows
	if len(rows) != 5 { // header, 1 data, 2 repeated, 1 blank
		t.Fatalf("%d rows: %+v", len(rows), rows)
	}
	if rows[1][0].Value != "Anna  Lang" || rows[1][1].Value != "2026-05-03" {
		t.Errorf("row: %+v", rows[1])
	}
	if len(rows[1]) != 2 {
		t.Errorf("collapsed column kept: %+v", rows[1])
	}
	if rows[3][0].Value != "3.5" || rows[3][1].Value != "25%" {
		t.Errorf("repeated row: %+v", rows[3])
	}
	text := ""
	for _, para := range wb.Paragraphs() {
		text += para.Text + "\n"
	}
	if strings.Contains(text, "Verborgen") || strings.Contains(text, "Geheim") {
		t.Errorf("hidden content indexed:\n%s", text)
	}
}

func TestODSEncrypted(t *testing.T) {
	p := writeZip(t, "e.ods", map[string]string{
		"content.xml":           "<x/>",
		"META-INF/manifest.xml": `<manifest><file-entry><encryption-data/></file-entry></manifest>`,
	})
	if _, err := ReadODS(p); err != ErrEncrypted {
		t.Fatalf("got %v", err)
	}
}

func TestLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<worksheet><sheetData>`)
	for i := 1; i <= MaxRows+10; i++ {
		b.WriteString(`<row><c t="inlineStr"><is><t>x</t></is></c></row>`)
	}
	b.WriteString(`</sheetData></worksheet>`)
	p := writeZip(t, "big.xlsx", map[string]string{
		"xl/workbook.xml":            `<workbook xmlns:r="r"><sheets><sheet name="S" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId1" Target="worksheets/s.xml"/></Relationships>`,
		"xl/worksheets/s.xml":        b.String(),
	})
	wb, err := ReadXLSX(p)
	if err != nil {
		t.Fatal(err)
	}
	if !wb.Sheets[0].Truncated || len(wb.Sheets[0].Rows) != MaxRows {
		t.Fatalf("truncated=%v rows=%d", wb.Sheets[0].Truncated, len(wb.Sheets[0].Rows))
	}
}

func TestColName(t *testing.T) {
	for c, want := range map[int]string{0: "A", 25: "Z", 26: "AA", 701: "ZZ", 702: "AAA"} {
		if got := colName(c); got != want {
			t.Errorf("colName(%d) = %s, want %s", c, got, want)
		}
	}
}

// A merged title row alone in its block is written once, and a share shows
// two decimals at most.
func TestBannerAndPercent(t *testing.T) {
	banner := Cell{Text, "Haushalt 2026"}
	wb := &Workbook{Sheets: []Sheet{{Name: "S", Rows: [][]Cell{{banner, banner, banner}}}}}
	var text []string
	for _, p := range wb.Paragraphs() {
		text = append(text, p.Text)
	}
	if got := strings.Join(text, "\n"); strings.Count(got, "Haushalt 2026") != 1 {
		t.Errorf("banner repeated: %q", got)
	}
	for in, want := range map[float64]string{0.294712765021554: "29.47%", 0.125: "12.5%", 1: "100%", 0.00004: "0%"} {
		if got := percentText(in); got != want {
			t.Errorf("percentText(%v) = %q, want %q", in, got, want)
		}
	}
}
