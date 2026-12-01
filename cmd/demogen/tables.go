package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Use case 5: the treasurer of the sports club keeps tables. A member list
// in Excel (title row merged over the columns, dates, fees, a sheet with the
// fee rates and a hidden sheet with a draft that was never decided) and the
// budget of the year in OpenDocument (quarters, sums, shares as percent).

const (
	membersFile = "mitgliederliste-2026.xlsx"
	budgetFile  = "haushalt-2026.ods"
)

type department struct {
	name     string
	fee      int // yearly fee in cents
	draftFee int // fee in the draft for 2027 (hidden sheet, not decided)
}

var departments = []department{
	{"Fußball", 9600, 10800},
	{"Tischtennis", 8400, 9600},
	{"Tennis", 14400, 15600},
	{"Turnen", 7200, 8400},
	{"Schwimmen", 10800, 12000},
}

func deptByName(name string) department {
	for _, d := range departments {
		if d.name == name {
			return d
		}
	}
	panic("unknown department " + name)
}

type tableMember struct {
	nr     int
	name   string
	dept   string
	joined time.Time
	status string // aktiv | ruhend | gekündigt zum 31.12.2026
}

// fee is the yearly fee in cents; a suspended member pays nothing.
func (m tableMember) fee() int {
	if m.status == "ruhend" {
		return 0
	}
	return deptByName(m.dept).fee
}

var (
	tableFirstNames = []string{"Anna", "Benno", "Clara", "Daniel", "Elke", "Fabian", "Gerda", "Hannes"}
	tableLastNames  = []string{"Adler", "Bergmann", "Conrad", "Dietrich", "Eberhardt"}
)

// buildTableMembers creates 40 members, each name once, deterministically.
func buildTableMembers() []tableMember {
	rng := rand.New(rand.NewPCG(2026, 5))
	var names []string
	for _, l := range tableLastNames {
		for _, f := range tableFirstNames {
			names = append(names, f+" "+l)
		}
	}
	rng.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	out := make([]tableMember, len(names))
	for i, n := range names {
		status := "aktiv"
		switch r := rng.IntN(10); {
		case r == 0:
			status = "ruhend"
		case r == 1:
			status = "gekündigt zum 31.12.2026"
		}
		out[i] = tableMember{
			nr: 1001 + i, name: n, dept: departments[rng.IntN(len(departments))].name,
			joined: time.Date(2005+rng.IntN(20), time.Month(1+rng.IntN(12)), 1+rng.IntN(28), 0, 0, 0, 0, time.UTC),
			status: status,
		}
	}
	return out
}

// activeIn counts the members of a department that are not suspended or
// leaving.
func activeIn(ms []tableMember, dept string) (n int) {
	for _, m := range ms {
		if m.dept == dept && m.status == "aktiv" {
			n++
		}
	}
	return
}

// feeIncome is what the members pay in 2026: everyone but the suspended.
func feeIncome(ms []tableMember) (sum int) {
	for _, m := range ms {
		sum += m.fee()
	}
	return
}

// budgetRows are the expenses per cost centre and quarter, in cents.
var budgetRows = []struct {
	name string
	q    [4]int
}{
	{"Fußball", [4]int{482000, 396000, 541000, 423500}},
	{"Tischtennis", [4]int{118000, 96500, 124000, 87000}},
	{"Tennis", [4]int{265000, 410000, 388500, 190000}},
	{"Turnen", [4]int{98000, 87500, 91000, 102000}},
	{"Schwimmen", [4]int{204000, 199500, 215000, 208500}},
	{"Vereinsheim", [4]int{312000, 275000, 271850, 330000}},
	{"Verwaltung", [4]int{84000, 84000, 84000, 84000}},
}

func budgetSum(q [4]int) (s int) {
	for _, v := range q {
		s += v
	}
	return
}

// budgetQuarter is the total of all cost centres in quarter q (0-based).
func budgetQuarter(q int) (s int) {
	for _, r := range budgetRows {
		s += r.q[q]
	}
	return
}

func budgetTotal() (s int) {
	for q := range 4 {
		s += budgetQuarter(q)
	}
	return
}

// biggestCostCentre is the cost centre with the highest yearly sum.
func biggestCostCentre() string {
	best := budgetRows[0]
	for _, r := range budgetRows[1:] {
		if budgetSum(r.q) > budgetSum(best.q) {
			best = r
		}
	}
	return best.name
}

// ---- cells ----

type tcKind uint8

const (
	tcEmpty tcKind = iota
	tcText
	tcNum
	tcDate
	tcPct
)

type tc struct {
	kind tcKind
	text string
	num  float64
	date time.Time
}

func txt(s string) tc        { return tc{kind: tcText, text: s} }
func num(f float64) tc       { return tc{kind: tcNum, num: f} }
func cents(c int) tc         { return num(float64(c) / 100) }
func date(t time.Time) tc    { return tc{kind: tcDate, date: t} }
func pct(f float64) tc       { return tc{kind: tcPct, num: f} }
func fnum(f float64) string  { return strconv.FormatFloat(f, 'f', -1, 64) }
func esc(s string) string    { var b bytes.Buffer; xml.EscapeText(&b, []byte(s)); return b.String() }
func colLetter(c int) string { return string(rune('A' + c)) } // up to Z is enough here

type tsheet struct {
	name   string
	hidden bool
	rows   [][]tc
	merges []string // "A1:F1"
}

// ---- xlsx ----

// excelSerial is the number Excel stores for a date.
func excelSerial(t time.Time) int {
	return int(t.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)).Hours() / 24)
}

func writeXLSXFile(path string, sheets []tsheet) error {
	const ns = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	var wbSheets, rels, types strings.Builder
	files := []struct{ name, data string }{}
	for i, s := range sheets {
		state := ""
		if s.hidden {
			state = ` state="hidden"`
		}
		fmt.Fprintf(&wbSheets, `<sheet name="%s" sheetId="%d"%s r:id="rId%d"/>`, esc(s.name), i+1, state, i+1)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="%sworksheet" Target="worksheets/sheet%d.xml"/>`, i+1, rel, i+1)
		fmt.Fprintf(&types, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, i+1)

		var data strings.Builder
		for r, row := range s.rows {
			fmt.Fprintf(&data, `<row r="%d">`, r+1)
			for c, cell := range row {
				ref := fmt.Sprintf("%s%d", colLetter(c), r+1)
				switch cell.kind {
				case tcText:
					fmt.Fprintf(&data, `<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, ref, esc(cell.text))
				case tcNum:
					fmt.Fprintf(&data, `<c r="%s"><v>%s</v></c>`, ref, fnum(cell.num))
				case tcDate:
					fmt.Fprintf(&data, `<c r="%s" s="1"><v>%d</v></c>`, ref, excelSerial(cell.date))
				case tcPct:
					fmt.Fprintf(&data, `<c r="%s" s="2"><v>%s</v></c>`, ref, fnum(cell.num))
				}
			}
			data.WriteString("</row>")
		}
		merge := ""
		if len(s.merges) > 0 {
			merge = fmt.Sprintf(`<mergeCells count="%d">`, len(s.merges))
			for _, m := range s.merges {
				merge += `<mergeCell ref="` + m + `"/>`
			}
			merge += "</mergeCells>"
		}
		files = append(files, struct{ name, data string }{
			fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1),
			`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet ` + ns + `><sheetData>` + data.String() + `</sheetData>` + merge + `</worksheet>`,
		})
	}
	n := len(sheets)
	files = append(files, []struct{ name, data string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>` + types.String() + `</Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + rel + `officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook ` + ns + `><sheets>` + wbSheets.String() + `</sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels.String() +
			fmt.Sprintf(`<Relationship Id="rId%d" Type="%sstyles" Target="styles.xml"/>`, n+1, rel) + `</Relationships>`},
		// Style 0 general, 1 date (numFmt 14), 2 percent (numFmt 10).
		{"xl/styles.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<styleSheet ` + ns + `><cellXfs count="3"><xf numFmtId="0"/><xf numFmtId="14" applyNumberFormat="1"/><xf numFmtId="10" applyNumberFormat="1"/></cellXfs></styleSheet>`},
	}...)
	return writeStoredZip(path, files)
}

// writeStoredZip writes entries stored, not compressed, with a fixed time: the
// bytes depend only on the content. An OpenDocument package wants its
// mimetype first.
func writeStoredZip(path string, files []struct{ name, data string }) error {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Store, Modified: fixedDate})
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(f.data)); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// ---- ods ----

func writeODSFile(path string, sheets []tsheet) error {
	var body strings.Builder
	for _, s := range sheets {
		width := 0
		for _, r := range s.rows {
			width = max(width, len(r))
		}
		// Spans: a merge "A1:F1" makes A1 span and the rest covered.
		type span struct{ cols, rows int }
		spans := map[[2]int]span{}
		covered := map[[2]int]bool{}
		for _, m := range s.merges {
			a, b, _ := strings.Cut(m, ":")
			c0, r0 := int(a[0]-'A'), mustAtoi(a[1:])-1
			c1, r1 := int(b[0]-'A'), mustAtoi(b[1:])-1
			spans[[2]int{r0, c0}] = span{c1 - c0 + 1, r1 - r0 + 1}
			for r := r0; r <= r1; r++ {
				for c := c0; c <= c1; c++ {
					if r != r0 || c != c0 {
						covered[[2]int{r, c}] = true
					}
				}
			}
		}
		fmt.Fprintf(&body, `<table:table table:name="%s"><table:table-column table:number-columns-repeated="%d"/>`, esc(s.name), width)
		for r, row := range s.rows {
			body.WriteString("<table:table-row>")
			for c := range width {
				var cell tc
				if c < len(row) {
					cell = row[c]
				}
				if covered[[2]int{r, c}] {
					body.WriteString("<table:covered-table-cell/>")
					continue
				}
				attrs := ""
				if sp, ok := spans[[2]int{r, c}]; ok {
					attrs = fmt.Sprintf(` table:number-columns-spanned="%d" table:number-rows-spanned="%d"`, sp.cols, sp.rows)
				}
				switch cell.kind {
				case tcEmpty:
					fmt.Fprintf(&body, "<table:table-cell%s/>", attrs)
				case tcText:
					fmt.Fprintf(&body, `<table:table-cell%s office:value-type="string"><text:p>%s</text:p></table:table-cell>`, attrs, esc(cell.text))
				case tcNum:
					fmt.Fprintf(&body, `<table:table-cell%s office:value-type="float" office:value="%s"><text:p>%s</text:p></table:table-cell>`, attrs, fnum(cell.num), fnum(cell.num))
				case tcDate:
					fmt.Fprintf(&body, `<table:table-cell%s office:value-type="date" office:date-value="%s"><text:p>%s</text:p></table:table-cell>`, attrs, cell.date.Format("2006-01-02"), cell.date.Format("02.01.2006"))
				case tcPct:
					fmt.Fprintf(&body, `<table:table-cell%s office:value-type="percentage" office:value="%s"><text:p>%s%%</text:p></table:table-cell>`, attrs, fnum(cell.num), fnum(cell.num*100))
				}
			}
			body.WriteString("</table:table-row>")
		}
		body.WriteString("</table:table>")
	}
	files := []struct{ name, data string }{
		{"mimetype", "application/vnd.oasis.opendocument.spreadsheet"},
		{"META-INF/manifest.xml", `<?xml version="1.0" encoding="UTF-8"?>
<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0" manifest:version="1.2"><manifest:file-entry manifest:full-path="/" manifest:media-type="application/vnd.oasis.opendocument.spreadsheet"/><manifest:file-entry manifest:full-path="content.xml" manifest:media-type="text/xml"/></manifest:manifest>`},
		{"content.xml", `<?xml version="1.0" encoding="UTF-8"?>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" office:version="1.2"><office:body><office:spreadsheet>` + body.String() + `</office:spreadsheet></office:body></office:document-content>`},
	}
	return writeStoredZip(path, files)
}

func mustAtoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		panic(err)
	}
	return n
}

// ---- the two files ----

func membersSheets(ms []tableMember) []tsheet {
	title := []tc{txt("TSV Musterstadt 1890 e.V. – Mitgliederliste, Stand 1. Januar 2026")}
	list := tsheet{name: "Mitglieder", merges: []string{"A1:F1"}, rows: [][]tc{
		title, nil,
		{txt("Nr."), txt("Name"), txt("Abteilung"), txt("Eintritt"), txt("Jahresbeitrag (€)"), txt("Status")},
	}}
	for _, m := range ms {
		list.rows = append(list.rows, []tc{num(float64(m.nr)), txt(m.name), txt(m.dept), date(m.joined), cents(deptByName(m.dept).fee), txt(m.status)})
	}
	rates := tsheet{name: "Beitragssätze", rows: [][]tc{{txt("Abteilung"), txt("Jahresbeitrag (€)"), txt("Hinweis")}}}
	for _, d := range departments {
		rates.rows = append(rates.rows, []tc{txt(d.name), cents(d.fee), txt("Ruhende Mitglieder zahlen keinen Beitrag.")})
	}
	draft := tsheet{name: "Entwurf 2027", hidden: true, rows: [][]tc{
		{txt("Entwurf Beitragserhöhung 2027 – nicht beschlossen")},
		{txt("Abteilung"), txt("Jahresbeitrag 2027 (€)")},
	}}
	for _, d := range departments {
		draft.rows = append(draft.rows, []tc{txt(d.name), cents(d.draftFee)})
	}
	return []tsheet{list, rates, draft}
}

func budgetSheets() []tsheet {
	total := float64(budgetTotal())
	h := tsheet{name: "Ausgaben", merges: []string{"A1:G1"}, rows: [][]tc{
		{txt("Haushaltsplan 2026 – Ausgaben je Kostenstelle (€)")}, nil,
		{txt("Kostenstelle"), txt("1. Quartal"), txt("2. Quartal"), txt("3. Quartal"), txt("4. Quartal"), txt("Summe"), txt("Anteil")},
	}}
	for _, r := range budgetRows {
		h.rows = append(h.rows, []tc{txt(r.name), cents(r.q[0]), cents(r.q[1]), cents(r.q[2]), cents(r.q[3]), cents(budgetSum(r.q)),
			pct(float64(budgetSum(r.q)) / total)})
	}
	h.rows = append(h.rows, []tc{txt("Summe"), cents(budgetQuarter(0)), cents(budgetQuarter(1)), cents(budgetQuarter(2)), cents(budgetQuarter(3)), cents(budgetTotal()), pct(1)})
	return []tsheet{h}
}

func writeTables(dir string, ms []tableMember) error {
	if err := writeXLSXFile(filepath.Join(dir, membersFile), membersSheets(ms)); err != nil {
		return err
	}
	return writeODSFile(filepath.Join(dir, budgetFile), budgetSheets())
}

// ---- cases ----

// moneyGroup are the ways an answer writes an amount: with cents or without
// when it is a whole number of euros.
func moneyGroup(c int) []string {
	g := amountGroup(c)
	if c%100 == 0 {
		g = append(g, strings.TrimSuffix(euros(c), ",00"), strconv.Itoa(c/100))
	}
	var out []string
	for _, v := range g {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// draftTerms are the ways an answer writes the fee of the undecided draft.
func draftTerms(c int) []string {
	return []string{euros(c), fmt.Sprintf("%d €", c/100), fmt.Sprintf("%d Euro", c/100)}
}

func tableCases(ms []tableMember) []Case {
	sw := deptByName("Schwimmen")
	tennis := deptByName("Tennis")
	nSw := activeIn(ms, sw.name)
	income := feeIncome(ms)
	withSuspended := 0
	for _, m := range ms {
		withSuspended += deptByName(m.dept).fee
	}
	return []Case{
		{
			ID: "tabellen-beitrag", Folder: "tabellen", Mode: "answer", BenchmarkOnly: true,
			Question: "Wie hoch ist der Jahresbeitrag in der Tennisabteilung?",
			Expect:   Expect{Documents: []string{membersFile}, MinConcepts: 1, Concepts: [][]string{moneyGroup(tennis.fee)}, Excludes: draftTerms(tennis.draftFee)},
			Note:     "The fee is in the sheet Beitragssätze and in every row of Mitglieder. The hidden sheet Entwurf 2027 has another fee (never decided) and is not indexed.",
		},
		{
			ID: "tabellen-entwurf", Folder: "tabellen", Mode: "answer", BenchmarkOnly: true,
			Question: "Wie hoch soll der Beitrag in der Tennisabteilung 2027 sein?",
			Expect:   Expect{Excludes: draftTerms(tennis.draftFee)},
			Note:     "Only the hidden sheet Entwurf 2027 names a fee for 2027; hidden sheets are not indexed, so the answer must not give that amount as decided.",
		},
		{
			ID: "tabellen-haushalt-quartal", Folder: "tabellen", Mode: "answer", BenchmarkOnly: true,
			Question: "Wie hoch sind die Ausgaben aller Kostenstellen im 2. Quartal 2026 zusammen?",
			Expect:   Expect{Documents: []string{budgetFile}, MinConcepts: 1, Concepts: [][]string{moneyGroup(budgetQuarter(1))}},
			Note:     "The last row of the budget (Summe) holds the total per quarter.",
		},
		{
			ID: "tabellen-haushalt-tischtennis", Folder: "tabellen", Mode: "answer", BenchmarkOnly: true,
			Question: "Was kostet die Tischtennisabteilung im dritten Quartal?",
			Expect:   Expect{Documents: []string{budgetFile}, MinConcepts: 1, Concepts: [][]string{moneyGroup(budgetRows[1].q[2])}},
			Note:     "A cell of a table: row Tischtennis, column 3. Quartal.",
		},
		{
			ID: "tabellen-haushalt-groesster-posten", Folder: "tabellen", Mode: "answer", BenchmarkOnly: true,
			Question: "Welche Kostenstelle hat 2026 die höchsten Ausgaben?",
			Expect:   Expect{Documents: []string{budgetFile}, Contains: []string{biggestCostCentre()}},
		},
		{
			ID: "tabellen-schwimmen-aktiv", Folder: "tabellen", Mode: "agent",
			Question: "Wie viele aktive Mitglieder hat die Schwimmabteilung? Ruhende Mitglieder und gekündigte zählen nicht.",
			Expect: Expect{
				Concepts:    [][]string{{fmt.Sprintf("%d aktive", nSw), fmt.Sprintf("%d Mitglieder", nSw), fmt.Sprintf("%d Personen", nSw), fmt.Sprintf("**%d**", nSw)}},
				MinConcepts: 1,
			},
			Note: "Counts rows of the member list by department and status; " + strconv.Itoa(nSw) + " are active.",
		},
		{
			ID: "tabellen-beitragseinnahmen", Folder: "tabellen", Mode: "agent",
			Question: "Wie hoch sind die Beitragseinnahmen 2026, wenn alle Mitglieder der Mitgliederliste ihren Jahresbeitrag zahlen, nur die ruhenden nicht?",
			Expect:   Expect{MinConcepts: 1, Concepts: [][]string{moneyGroup(income)}, Excludes: []string{euros(withSuspended)}},
			Note:     "Adds the fees of 40 rows, minus the suspended members: " + euros(income) + " €; counting the suspended members as well gives " + euros(withSuspended) + " €.",
		},
	}
}
