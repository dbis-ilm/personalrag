package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dbis-ilm/personalrag/internal/ingest"
	"github.com/dbis-ilm/personalrag/internal/ocr"
)

const committed = "../../demo"

var scanFingerprint = regexp.MustCompile(`layout:[0-9a-f]{64}`)

// The committed corpus must be what the generator writes; otherwise a
// benchmark would check answers against stale expectations.
func TestCorpusUpToDate(t *testing.T) {
	dir := t.TempDir()
	if err := generate(dir); err != nil {
		t.Fatal(err)
	}
	var want []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			want = append(want, rel)
		}
		return nil
	})
	var have []string
	filepath.WalkDir(committed, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != "README.md" && !strings.HasPrefix(d.Name(), ".") { // not the README, nor files the file manager adds (.DS_Store)
			rel, _ := filepath.Rel(committed, p)
			have = append(have, rel)
		}
		return nil
	})
	if !slices.Equal(want, have) {
		t.Fatalf("demo/ has %v, the generator writes %v; run go run ./cmd/demogen", have, want)
	}
	for _, rel := range want {
		a, _ := os.ReadFile(filepath.Join(dir, rel))
		b, _ := os.ReadFile(filepath.Join(committed, rel))
		// Scans carry their layout's fingerprint; their pixels may differ
		// between platforms.
		if fa := scanFingerprint.Find(a); fa != nil {
			if !bytes.Equal(fa, scanFingerprint.Find(b)) {
				t.Errorf("demo/%s is out of date; run go run ./cmd/demogen", filepath.ToSlash(rel))
			}
			continue
		}
		if !bytes.Equal(a, b) {
			t.Errorf("demo/%s is out of date; run go run ./cmd/demogen", filepath.ToSlash(rel))
		}
	}
}

func extract(t *testing.T, path string) []string {
	t.Helper()
	paras, _, err := ingest.Extract(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(paras))
	for i, p := range paras {
		out[i] = p.Text
	}
	return out
}

// listAfter returns the names of the paragraph starting with heading.
func listAfter(paras []string, heading string) []string {
	for _, p := range paras {
		lines := strings.Split(p, "\n")
		if strings.TrimSpace(lines[0]) == heading {
			var names []string
			for _, l := range lines[1:] {
				if l = strings.TrimSpace(l); l != "" && !strings.HasSuffix(l, ":") {
					names = append(names, personName(l))
				}
			}
			return names
		}
	}
	return nil
}

// The protocols extract the way the expectations assume: participants in
// a list of their own, apart from guests and the excused.
func TestProtocolsExtract(t *testing.T) {
	for _, s := range buildSessions() {
		if s.number == scanSession {
			continue
		}
		paras := extract(t, filepath.Join(committed, "protokolle", s.file()))
		var want []string
		for _, p := range s.present {
			want = append(want, personName(p))
		}
		if got := listAfter(paras, "Teilnehmer/-innen:"); !slices.Equal(got, want) {
			t.Errorf("%s participants:\n got %v\nwant %v", s.file(), got, want)
		}
		var guests []string
		for _, g := range s.printedGuests() {
			guests = append(guests, personName(g))
		}
		if got := listAfter(paras, "Gäste:"); !slices.Equal(got, guests) {
			t.Errorf("%s guests:\n got %v\nwant %v", s.file(), got, guests)
		}
	}
}

var carRE = regexp.MustCompile(`Dienstwagen|Firmenwagen|Dienstfahrzeug`)

func TestOffersExtract(t *testing.T) {
	offers := buildOffers()
	hits, _ := carFiles(offers)
	if len(hits) != 9 {
		t.Fatalf("%d offers with a company car", len(hits))
	}
	for _, o := range offers {
		text := strings.Join(extract(t, filepath.Join(committed, "angebote", o.file())), "\n")
		if got, want := carRE.MatchString(text), slices.Contains(hits, o.file()); got != want {
			t.Errorf("%s: offers a company car %v, want %v", o.file(), got, want)
		}
	}
}

// The scanned protocol has no text layer; with OCR its participants and
// the clubhouse topic are readable.
func TestScanNeedsOCR(t *testing.T) {
	if !ocr.Available() {
		t.Skip("no OCR on this system")
	}
	if testing.Short() {
		t.Skip("OCR takes about 25 s on first use")
	}
	var s session
	for _, x := range buildSessions() {
		if x.number == scanSession {
			s = x
		}
	}
	text := strings.Join(extract(t, filepath.Join(committed, "protokolle", s.file())), "\n")
	if !strings.Contains(text, "Vereinsheim") {
		t.Error("clubhouse topic not recognised")
	}
	for _, p := range s.present {
		if n := personName(p); !strings.Contains(text, n) {
			t.Errorf("participant %s not recognised", n)
		}
	}
}

// The notes extract with their section headings on the pages the table of
// contents names, and the page question's expectation matches.
func TestScriptExtract(t *testing.T) {
	_, pages := scriptPages()
	paras, _, err := ingest.Extract(context.Background(), filepath.Join(committed, "skript", scriptFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, num := range []string{"3.1", "3.3", "3.6", "6.2"} {
		found := false
		for _, p := range paras {
			if strings.HasPrefix(p.Text, num+" ") && p.PageNum == pages[num] {
				found = true
			}
		}
		if !found {
			t.Errorf("section %s not on page %d", num, pages[num])
		}
	}
	text := strings.Join(strings.Fields(strings.Join(extract(t, filepath.Join(committed, "skript", scriptFile)), " ")), " ")
	for _, s := range []string{"two-phase locking protocol (2PL)", "two-phase commit protocol (2PC)", "wait-for graph"} {
		if !strings.Contains(text, s) {
			t.Errorf("notes lack %q", s)
		}
	}
}

// The thesis shows its length only through the table of contents and has
// thesisSources references and no declaration of authorship.
func TestThesisExtract(t *testing.T) {
	text := strings.Join(extract(t, filepath.Join(committed, "pruefung", "arbeit", thesisFile)), "\n")
	if !strings.Contains(text, fmt.Sprintf("Anhang A: Messergebnisse\t%d", thesisBodyPages+1)) {
		t.Error("table of contents without the appendix page")
	}
	refs := 0
	for _, l := range strings.Split(text[strings.LastIndex(text, "Literaturverzeichnis"):], "\n") {
		if regexp.MustCompile(`\(\d{4}\):`).MatchString(l) {
			refs++
		}
	}
	if refs != thesisSources {
		t.Errorf("%d references, want %d", refs, thesisSources)
	}
	if strings.Contains(text, "Erklärung") {
		t.Error("thesis contains a declaration")
	}
	rules := strings.Join(extract(t, filepath.Join(committed, "pruefung", "regeln", regulationsFile)), "\n")
	for _, s := range []string{"40 bis 60 Seiten", "Eigenständigkeitserklärung"} {
		if !strings.Contains(rules, s) {
			t.Errorf("regulations lack %q", s)
		}
	}
}

// The personal documents extract so that each notice period is in its own
// document only (so a concept group names one contract), the amounts of
// the cases are in the texts, and the invoices carry no notice period.
func TestPapersExtract(t *testing.T) {
	texts := map[string]string{}
	for _, p := range papers {
		texts[p.file] = strings.ToLower(strings.Join(extract(t, filepath.Join(committed, "unterlagen", p.file)), "\n"))
	}
	for _, p := range papers {
		for _, w := range p.notice {
			for file, text := range texts {
				if got, want := strings.Contains(text, strings.ToLower(w)), file == p.file; got && !want {
					t.Errorf("%q (notice of %s) also appears in %s", w, p.file, file)
				}
			}
		}
		if p.notice != nil {
			found := false
			for _, w := range p.notice {
				found = found || strings.Contains(texts[p.file], strings.ToLower(w))
			}
			if !found {
				t.Errorf("%s names none of %v", p.file, p.notice)
			}
		}
	}
	for file, want := range map[string]string{
		carInsFile: "412,50", "haftpflichtversicherung.pdf": "64,80", rentFile: "970,00", phoneFile: phoneRenewDate,
		gymFile: gymMemberNo, "stromvertrag.pdf": "78,00", "rechnung-zahnarzt-2026-03.pdf": "186,40", "rechnung-waschmaschine-reparatur.pdf": "249,00",
	} {
		if !strings.Contains(texts[file], strings.ToLower(want)) {
			t.Errorf("%s lacks %q", file, want)
		}
	}
	if got := euros(fixedYearCents()); got != "13.831,98" {
		t.Errorf("fixed yearly costs %s, the notes assume 13.831,98", got)
	}
	if got := englishEuros(1383198); got != "13,831.98" {
		t.Errorf("englishEuros = %s", got)
	}
}

func TestPersonName(t *testing.T) {
	for in, want := range map[string]string{
		"Herr Martin Albers (Vorsitz)":          "Martin Albers",
		"Herr Dr. Thomas Engel":                 "Thomas Engel",
		"Frau Renate Kühn (Kassenprüferin)":     "Renate Kühn",
		"Herr Tim Köhler (i. V. Frau Schubert)": "Tim Köhler",
		"Frau Lea Schubert":                     "Lea Schubert",
		"Frau Prof. Dr. Eva Kirchner (TOP 3)":   "Eva Kirchner",
	} {
		if got := personName(in); got != want {
			t.Errorf("personName(%q) = %q, want %q", in, got, want)
		}
	}
}

// The tables extract as the expectations assume: the member rows and the fee
// rates are in the index, the hidden draft is not, the budget has its quarter
// sums and a title row written once.
func TestTablesExtract(t *testing.T) {
	ms := buildTableMembers()
	text := strings.Join(extract(t, filepath.Join(committed, "tabellen", membersFile)), "\n")
	for _, m := range ms {
		if !strings.Contains(text, fmt.Sprintf("%d | %s | %s", m.nr, m.name, m.dept)) {
			t.Errorf("member %d %s not in the text", m.nr, m.name)
		}
	}
	if strings.Contains(text, "Entwurf") || strings.Contains(text, "156") {
		t.Error("the hidden sheet leaked into the index")
	}
	if n := strings.Count(text, "Mitgliederliste, Stand"); n != 1 {
		t.Errorf("title row %d times, want once", n)
	}
	if n := activeIn(ms, "Schwimmen"); n < 3 || n == 7 {
		t.Errorf("the swimming count %d does not separate active from all members", n)
	}
	if got := euros(feeIncome(ms)); strings.Contains(text, got) {
		t.Errorf("fee income %s must not be in the text (the agent has to add it up)", got)
	}

	budget := strings.Join(extract(t, filepath.Join(committed, "tabellen", budgetFile)), "\n")
	for _, want := range []string{"Summe | 15630 | 15485 | 17153.5 | 14250 | 62518.5 | 100%", "Tischtennis | 1180 | 965 | 1240 | 870 | 4255 | 6.81%"} {
		if !strings.Contains(budget, want) {
			t.Errorf("budget lacks %q", want)
		}
	}
	if n := strings.Count(budget, "Haushaltsplan 2026"); n != 1 {
		t.Errorf("budget title %d times, want once", n)
	}
	if budgetQuarter(1) != 1548500 {
		t.Errorf("quarter 2 total %d", budgetQuarter(1))
	}
	if biggestCostCentre() != "Fußball" {
		t.Errorf("biggest cost centre %s", biggestCostCentre())
	}
}

// A case limited to one document is no example question for the collection.
func TestDocumentCasesAreBenchmarkOnly(t *testing.T) {
	n := 0
	for _, c := range buildCases(buildSessions(), buildOffers()).Cases {
		if c.Document == "" {
			continue
		}
		n++
		if !c.BenchmarkOnly {
			t.Errorf("%s: a case with a document must be benchmark_only", c.ID)
		}
	}
	if n == 0 {
		t.Error("no case with a document")
	}
}
