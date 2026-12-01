package sheet

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
	"time"
)

// ReadXLSX reads an .xlsx (or .xlsm) file.
func ReadXLSX(file string) (*Workbook, error) {
	zr, err := zip.OpenReader(file)
	if err != nil {
		if errors.Is(err, zip.ErrFormat) {
			// Excel stores a password-protected workbook as an OLE2 file.
			return nil, fmt.Errorf("not a readable .xlsx (encrypted or damaged): %w", err)
		}
		return nil, err
	}
	defer zr.Close()
	z, err := newPackage(&zr.Reader)
	if err != nil {
		return nil, err
	}

	wbDoc, err := z.open("xl/workbook.xml")
	if err != nil {
		return nil, err
	}
	var wbx struct {
		Pr struct {
			Date1904 string `xml:"date1904,attr"`
		} `xml:"workbookPr"`
		Sheets []struct {
			Name  string `xml:"name,attr"`
			State string `xml:"state,attr"`
			RID   string `xml:"id,attr"` // r:id
		} `xml:"sheets>sheet"`
	}
	err = xml.NewDecoder(wbDoc).Decode(&wbx)
	wbDoc.Close()
	if err != nil {
		return nil, fmt.Errorf("workbook.xml: %w", err)
	}
	date1904 := wbx.Pr.Date1904 == "1" || wbx.Pr.Date1904 == "true"

	rels, err := z.relationships("xl/_rels/workbook.xml.rels")
	if err != nil {
		return nil, err
	}
	shared, err := z.sharedStrings()
	if err != nil {
		return nil, err
	}
	dateXF, percentXF, err := z.styles()
	if err != nil {
		return nil, err
	}

	wb := &Workbook{}
	cells := 0
	for _, s := range wbx.Sheets {
		target, ok := rels[s.RID]
		if !ok {
			return nil, fmt.Errorf("sheet %q has no part", s.Name)
		}
		sh := Sheet{Name: s.Name, Hidden: s.State == "hidden" || s.State == "veryHidden"}
		p := &xlsxSheet{
			b:        builder{sheet: &sh, cells: &cells},
			shared:   shared,
			dateXF:   dateXF,
			percent:  percentXF,
			date1904: date1904,
		}
		if err := z.readSheet(target, p); err != nil {
			return nil, fmt.Errorf("sheet %q: %w", s.Name, err)
		}
		wb.Sheets = append(wb.Sheets, sh)
	}
	return wb, nil
}

// pkg is a zip package with a bound on the bytes read from it.
type pkg struct {
	files map[string]*zip.File
	spent int64 // bytes handed out so far
}

func newPackage(zr *zip.Reader) (*pkg, error) {
	if len(zr.File) > maxZipEntries {
		return nil, fmt.Errorf("too many entries in the file (%d)", len(zr.File))
	}
	p := &pkg{files: map[string]*zip.File{}}
	var total uint64
	for _, f := range zr.File {
		total += f.UncompressedSize64
		p.files[f.Name] = f
	}
	if total > MaxUnpacked {
		return nil, fmt.Errorf("the file unpacks to more than %d MB", MaxUnpacked>>20)
	}
	return p, nil
}

// open returns a part's reader; reading past MaxUnpacked in total fails.
func (p *pkg) open(name string) (io.ReadCloser, error) {
	f, ok := p.files[strings.TrimPrefix(name, "/")]
	if !ok {
		return nil, fmt.Errorf("part %s is missing", name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	return &limitedPart{ReadCloser: rc, p: p}, nil
}

type limitedPart struct {
	io.ReadCloser
	p *pkg
}

func (l *limitedPart) Read(b []byte) (int, error) {
	n, err := l.ReadCloser.Read(b)
	l.p.spent += int64(n)
	if l.p.spent > MaxUnpacked {
		return n, errors.New("the file unpacks to too much data")
	}
	return n, err
}

// relationships maps relationship ids to part names, resolved against the
// folder of the part that owns the .rels file.
func (p *pkg) relationships(relsName string) (map[string]string, error) {
	rc, err := p.open(relsName)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var doc struct {
		Rel []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := xml.NewDecoder(rc).Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s: %w", relsName, err)
	}
	base := path.Dir(path.Dir(relsName)) // "xl/_rels/x.rels" -> "xl"
	out := map[string]string{}
	for _, r := range doc.Rel {
		t := r.Target
		if strings.HasPrefix(t, "/") {
			out[r.ID] = strings.TrimPrefix(t, "/")
		} else {
			out[r.ID] = path.Join(base, t)
		}
	}
	return out, nil
}

// sharedStrings reads xl/sharedStrings.xml; a workbook without text has none.
func (p *pkg) sharedStrings() ([]string, error) {
	if _, ok := p.files["xl/sharedStrings.xml"]; !ok {
		return nil, nil
	}
	rc, err := p.open("xl/sharedStrings.xml")
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var out []string
	var cur strings.Builder
	inSI, inT, inPhonetic := false, false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("sharedStrings.xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "rPh": // phonetic hints (furigana), not part of the text
				inPhonetic = true
			case "t":
				inT = inSI && !inPhonetic
			}
		case xml.CharData:
			if inT {
				cur.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "rPh":
				inPhonetic = false
			case "si":
				out = append(out, cur.String())
				inSI = false
			}
		}
	}
}

// styles reads xl/styles.xml and reports, per cell format index (the s
// attribute of a cell), whether it shows a date or a percentage.
func (p *pkg) styles() (date, percent []bool, err error) {
	if _, ok := p.files["xl/styles.xml"]; !ok {
		return nil, nil, nil
	}
	rc, err := p.open("xl/styles.xml")
	if err != nil {
		return nil, nil, err
	}
	defer rc.Close()
	var doc struct {
		NumFmts []struct {
			ID   int    `xml:"numFmtId,attr"`
			Code string `xml:"formatCode,attr"`
		} `xml:"numFmts>numFmt"`
		XFs []struct {
			NumFmtID int `xml:"numFmtId,attr"`
		} `xml:"cellXfs>xf"`
	}
	if err := xml.NewDecoder(rc).Decode(&doc); err != nil {
		return nil, nil, fmt.Errorf("styles.xml: %w", err)
	}
	custom := map[int]string{}
	for _, f := range doc.NumFmts {
		custom[f.ID] = f.Code
	}
	for _, xf := range doc.XFs {
		d, pc := false, false
		switch id := xf.NumFmtID; {
		case id >= 14 && id <= 22, id >= 45 && id <= 47:
			d = true
		case id == 9 || id == 10:
			pc = true
		default:
			if code, ok := custom[id]; ok {
				d, pc = formatKind(code)
			}
		}
		date = append(date, d)
		percent = append(percent, pc)
	}
	return date, percent, nil
}

// formatKind classifies a custom number format code.
func formatKind(code string) (date, percent bool) {
	// Drop quoted text, [colors/locales] and escaped characters first: they
	// may contain letters that look like date fields.
	var b strings.Builder
	for i := 0; i < len(code); i++ {
		switch ch := code[i]; ch {
		case '"':
			for i++; i < len(code) && code[i] != '"'; i++ {
			}
		case '[':
			for i++; i < len(code) && code[i] != ']'; i++ {
			}
		case '\\', '_', '*':
			i++
		default:
			b.WriteByte(ch)
		}
	}
	c := strings.ToLower(b.String())
	if c == "general" {
		return false, false
	}
	return strings.ContainsAny(c, "ymdhs"), strings.Contains(c, "%")
}

// xlsxSheet holds the per-sheet parsing state.
type xlsxSheet struct {
	b        builder
	shared   []string
	dateXF   []bool
	percent  []bool
	date1904 bool
}

// readSheet streams one worksheet part.
func (p *pkg) readSheet(name string, s *xlsxSheet) error {
	rc, err := p.open(name)
	if err != nil {
		return err
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)

	hiddenCol := map[int]bool{}
	var merges []merge
	var row []Cell
	nextRow, nextCol := 0, 0
	rowHidden := false
	rowNum := 0

	for !s.b.full() {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			if t.Name.Local == "row" && !rowHidden {
				s.b.add(rowNum, row)
			}
		case xml.StartElement:
			switch t.Name.Local {
			case "col":
				var lo, hi int
				hidden := false
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "min":
						lo, _ = strconv.Atoi(a.Value)
					case "max":
						hi, _ = strconv.Atoi(a.Value)
					case "hidden":
						hidden = a.Value == "1" || a.Value == "true"
					}
				}
				for c := lo; hidden && c <= hi && c <= maxColumn; c++ {
					hiddenCol[c-1] = true
				}
			case "row":
				idx := nextRow
				rowHidden = false
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "r":
						if n, err := strconv.Atoi(a.Value); err == nil && n >= 1 {
							idx = n - 1
						}
					case "hidden":
						rowHidden = a.Value == "1" || a.Value == "true"
					}
				}
				// Rows without cells are not in the file. One blank row is
				// enough to keep two tables apart.
				if idx > nextRow {
					s.b.addBlank()
				}
				nextRow, rowNum = idx+1, idx+1
				row, nextCol = nil, 0
			case "c":
				col, c, err := s.cell(dec, t, nextCol)
				if err != nil {
					return err
				}
				nextCol = col + 1
				if !hiddenCol[col] && c.Kind != Empty {
					row = setCell(row, col, c)
				}
			case "mergeCell":
				for _, a := range t.Attr {
					if m, ok := parseRange(a.Value); ok && a.Name.Local == "ref" {
						merges = append(merges, m)
					}
				}
			}
		}
	}
	fillMerges(s.b.sheet, merges)
	return nil
}

// parseRange reads "A1:C3" (or a single cell "B2") as a zero-based range.
func parseRange(ref string) (merge, bool) {
	from, to, _ := strings.Cut(ref, ":")
	if to == "" {
		to = from
	}
	c0, r0, err0 := parseRef(from)
	c1, r1, err1 := parseRef(to)
	if err0 != nil || err1 != nil || r0 < 0 || r1 < 0 {
		return merge{}, false
	}
	return merge{r0, c0, r1, c1}, true
}

// cell reads one <c> element; it returns the zero-based column and the
// value. Without an r attribute the cell follows the previous one.
func (s *xlsxSheet) cell(dec *xml.Decoder, se xml.StartElement, nextCol int) (int, Cell, error) {
	var ref, typ string
	style := -1
	for _, a := range se.Attr {
		switch a.Name.Local {
		case "r":
			ref = a.Value
		case "t":
			typ = a.Value
		case "s":
			style, _ = strconv.Atoi(a.Value)
		}
	}
	col := nextCol // the r attribute is optional
	if ref != "" {
		var err error
		if col, _, err = parseRef(ref); err != nil {
			return 0, Cell{}, err
		}
	}
	var v, inline strings.Builder
	var field *strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return 0, Cell{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "v":
				field = &v
			case "t": // inline string; formulas and phonetics are skipped
				field = &inline
			}
		case xml.CharData:
			if field != nil {
				field.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v", "t":
				field = nil
			case "c":
				return col, s.value(typ, style, v.String(), inline.String()), nil
			}
		}
	}
}

func (s *xlsxSheet) value(typ string, style int, v, inline string) Cell {
	flag := func(xf []bool) bool { return style >= 0 && style < len(xf) && xf[style] }
	switch typ {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || i < 0 || i >= len(s.shared) {
			return Cell{}
		}
		return textCell(s.shared[i])
	case "inlineStr":
		return textCell(inline)
	case "str":
		return textCell(v)
	case "b":
		if strings.TrimSpace(v) == "1" {
			return Cell{Bool, "TRUE"}
		}
		return Cell{Bool, "FALSE"}
	case "e":
		return Cell{Error, strings.TrimSpace(v)}
	case "d": // ISO 8601 date written as text
		return Cell{Date, strings.TrimSuffix(strings.TrimSpace(v), "T00:00:00")}
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return Cell{}
	}
	f, err := strconv.ParseFloat(v, 64)
	switch {
	case err != nil:
		return textCell(v)
	case flag(s.dateXF):
		return Cell{Date, excelDate(f, s.date1904)}
	case flag(s.percent):
		return Cell{Number, numberText(strconv.FormatFloat(f*100, 'f', -1, 64)) + "%"}
	}
	return Cell{Number, numberText(v)}
}

func textCell(s string) Cell {
	if strings.TrimSpace(s) == "" {
		return Cell{}
	}
	return Cell{Text, s}
}

// excelDate converts an Excel serial number to ISO 8601: a date, a time when
// the serial is below one day, else date and time.
func excelDate(serial float64, date1904 bool) string {
	epoch := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC) // absorbs Excel's 1900 leap-year bug
	if date1904 {
		epoch = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	if serial < 0 || serial > 2_958_465 { // 9999-12-31
		return strconv.FormatFloat(serial, 'f', -1, 64)
	}
	days := math.Floor(serial)
	secs := math.Round((serial - days) * 86400)
	t := epoch.AddDate(0, 0, int(days)).Add(time.Duration(secs) * time.Second)
	switch {
	case secs == 0:
		return t.Format("2006-01-02")
	case days == 0:
		return t.Format("15:04:05")
	}
	return t.Format("2006-01-02 15:04:05")
}
