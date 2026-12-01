package ocr

import (
	"errors"
	"math"
	"strings"
	"testing"
)

// Windows PowerShell 5.1 writes an array of one element as the element, and
// the output of the script may carry a byte order mark.
func TestParseWinResult(t *testing.T) {
	const out = "\xef\xbb\xbf" + `{"ok":true,"engine":"de-DE","languages":"de-DE","pages":[
		{"w":1000,"h":2000,"lines":{"t":"Protokoll","x":100,"y":200,"w":300,"h":40}},
		{"w":1000,"h":2000,"lines":[]},
		{"w":1000,"h":2000,"lines":[{"t":"a","x":0,"y":0,"w":10,"h":20},{"t":"b","x":500,"y":1000,"w":10,"h":60}]}]}`
	res, err := parseWinResult([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Languages) != 1 || res.Languages[0] != "de-DE" {
		t.Errorf("languages: %v", res.Languages)
	}
	pages, err := res.pages()
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 3 || len(pages[0]) != 1 || len(pages[1]) != 0 || len(pages[2]) != 2 {
		t.Fatalf("pages: %+v", pages)
	}
	// Pixels become fractions: Y and H of the page height, X of its width.
	l := pages[0][0]
	if l.Text != "Protokoll" || math.Abs(l.X-0.1) > 1e-9 || math.Abs(l.Y-0.1) > 1e-9 || math.Abs(l.H-0.02) > 1e-9 {
		t.Errorf("line: %+v", l)
	}
	if b := pages[2][1]; math.Abs(b.Y-0.5) > 1e-9 || math.Abs(b.H-0.03) > 1e-9 {
		t.Errorf("line: %+v", b)
	}
}

func TestParseWinResultErrors(t *testing.T) {
	for in, check := range map[string]func(error) bool{
		`{"ok":false,"code":"no-language","error":"x"}`:    func(e error) bool { return errors.Is(e, ErrNoLanguage) },
		`{"ok":false,"code":"restricted","error":"x"}`:     func(e error) bool { return errors.Is(e, ErrRestricted) },
		`{"ok":false,"code":"open","error":"cannot open"}`: func(e error) bool { return e.Error() == "cannot open" },
		`{"ok":false}`: func(e error) bool { return strings.Contains(e.Error(), "unknown") },
		``:             func(e error) bool { return strings.Contains(e.Error(), "no result") },
		`not json`:     func(e error) bool { return strings.Contains(e.Error(), "unreadable") },
	} {
		if _, err := parseWinResult([]byte(in)); err == nil || !check(err) {
			t.Errorf("%q: %v", in, err)
		}
	}
	// A page with lines but no image size cannot be converted.
	res, _ := parseWinResult([]byte(`{"ok":true,"pages":[{"w":0,"h":0,"lines":[{"t":"a","x":1,"y":1,"w":1,"h":1}]}]}`))
	if _, err := res.pages(); err == nil {
		t.Error("page without size accepted")
	}
	// The message names the missing language and where to install it.
	if msg := ErrNoLanguage.Error(); !strings.Contains(msg, "German") || !strings.Contains(msg, "Optical character recognition") {
		t.Errorf("message: %s", msg)
	}
}

func TestWinStatus(t *testing.T) {
	de := &winResult{Engine: "de-DE", Languages: list[string]{"de-DE", "en-US"}}
	if s := de.status(); !strings.Contains(s, "de-DE") || strings.Contains(s, "less well") {
		t.Errorf("german: %s", s)
	}
	en := &winResult{Engine: "en-US", Languages: list[string]{"en-US"}}
	if s := en.status(); !strings.Contains(s, "German is not installed") {
		t.Errorf("english only: %s", s)
	}
}

// The script is ASCII (Windows PowerShell 5.1 reads a file without a byte
// order mark in the ANSI code page) and uses the two Windows interfaces.
func TestWinScript(t *testing.T) {
	for i := 0; i < len(winScript); i++ {
		if winScript[i] > 0x7e || winScript[i] < 0x09 {
			t.Fatalf("non-ASCII byte %#x at %d", winScript[i], i)
		}
	}
	for _, s := range []string{"Windows.Data.Pdf.PdfDocument", "Windows.Media.Ocr.OcrEngine", "AvailableRecognizerLanguages", "FullLanguage", "[switch]$Probe"} {
		if !strings.Contains(winScript, s) {
			t.Errorf("script lacks %q", s)
		}
	}
}
