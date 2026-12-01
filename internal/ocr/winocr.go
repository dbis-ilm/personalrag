package ocr

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// The Windows variant reads a scanned PDF with a PowerShell script
// (winocr.ps1) that uses Windows.Data.Pdf and Windows.Media.Ocr. This file
// holds what does not depend on Windows, so it is tested everywhere: the
// script, the parsing of its JSON and the conversion of pixel boxes to the
// fractions of Line.

//go:embed winocr.ps1
var winScript string

// ErrNoLanguage: Windows has no text recognition language installed.
var ErrNoLanguage = errors.New("Windows has no text recognition language installed; add the optional feature \"Optical character recognition\" for German (Settings > Time & language > Language & region > German > Language options)")

// ErrRestricted: PowerShell does not run scripts with the needed features.
var ErrRestricted = errors.New("PowerShell is restricted on this computer (Constrained Language Mode or AppLocker) and cannot run the text recognition")

// list decodes a JSON array, or a single value: Windows PowerShell 5.1 writes
// an array of one element as the element itself.
type list[T any] []T

func (l *list[T]) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch {
	case len(b) == 0 || string(b) == "null":
		*l = nil
		return nil
	case b[0] == '[':
		var s []T
		err := json.Unmarshal(b, &s)
		*l = s
		return err
	}
	var one T
	if err := json.Unmarshal(b, &one); err != nil {
		return err
	}
	*l = list[T]{one}
	return nil
}

type winLine struct {
	T string  `json:"t"`
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type winPage struct {
	W     float64       `json:"w"`
	H     float64       `json:"h"`
	Lines list[winLine] `json:"lines"`
}

// winResult is the script's answer.
type winResult struct {
	OK        bool          `json:"ok"`
	Code      string        `json:"code"`
	Error     string        `json:"error"`
	Engine    string        `json:"engine"`    // language tag in use, "de-DE"
	Languages list[string]  `json:"languages"` // installed recognition languages
	Pages     list[winPage] `json:"pages"`
}

// parseWinResult decodes the script's output and turns a failure into an
// error.
func parseWinResult(data []byte) (*winResult, error) {
	data = bytes.TrimPrefix(bytes.TrimSpace(data), []byte("\xef\xbb\xbf"))
	if len(data) == 0 {
		return nil, errors.New("the text recognition script wrote no result")
	}
	var r winResult
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("unreadable result of the text recognition script: %w", err)
	}
	if r.OK {
		return &r, nil
	}
	switch r.Code {
	case "no-language":
		return nil, ErrNoLanguage
	case "restricted":
		return nil, ErrRestricted
	}
	if r.Error == "" {
		r.Error = "unknown error"
	}
	return nil, errors.New(r.Error)
}

// pages converts the pixel boxes to the fractions of the page height that
// Line wants (Y and H of the height; X, like Vision's, of the width).
func (r *winResult) pages() ([][]Line, error) {
	out := make([][]Line, len(r.Pages))
	for i, p := range r.Pages {
		if len(p.Lines) > 0 && (p.W <= 0 || p.H <= 0) {
			return nil, fmt.Errorf("page %d: no image size in the result", i+1)
		}
		for _, l := range p.Lines {
			out[i] = append(out[i], Line{Text: l.T, X: l.X / p.W, Y: l.Y / p.H, H: l.H / p.H})
		}
	}
	return out, nil
}

// status describes the recognition for the diagnostics.
func (r *winResult) status() string {
	s := "Windows.Media.Ocr, language " + r.Engine
	if len(r.Languages) > 0 {
		s += " (installed: " + strings.Join(r.Languages, ", ") + ")"
	}
	if !strings.HasPrefix(strings.ToLower(r.Engine), "de") {
		s += "; German is not installed, German text is read less well"
	}
	return s
}
