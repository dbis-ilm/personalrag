package sheet

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ReadODS reads an OpenDocument spreadsheet.
func ReadODS(file string) (*Workbook, error) {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	z, err := newPackage(&zr.Reader)
	if err != nil {
		return nil, err
	}
	if m, err := z.open("META-INF/manifest.xml"); err == nil {
		raw, _ := io.ReadAll(io.LimitReader(m, 1<<20))
		m.Close()
		if strings.Contains(string(raw), "encryption-data") {
			return nil, ErrEncrypted
		}
	}
	rc, err := z.open("content.xml")
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return readODSContent(xml.NewDecoder(rc))
}

func attr(se xml.StartElement, local string) string {
	for _, a := range se.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func repeat(se xml.StartElement, local string) int {
	n, err := strconv.Atoi(attr(se, local))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

func hiddenVisibility(v string) bool {
	return v == "collapse" || v == "collapsed" || v == "filtered"
}

func readODSContent(dec *xml.Decoder) (*Workbook, error) {
	wb := &Workbook{}
	cells := 0
	hiddenStyle := map[string]bool{} // automatic table styles with display=false
	var (
		b          *builder
		merges     []merge
		hiddenCols map[int]bool
		colIdx     int
		rowIdx     int
		row        []Cell
		rowHidden  bool
		rowRepeat  int
		curStyle   string
	)
	endTable := func() {
		if b != nil {
			fillMerges(b.sheet, merges)
			wb.Sheets = append(wb.Sheets, *b.sheet)
			b = nil
		}
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("content.xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "style":
				curStyle = attr(t, "name")
			case "table-properties":
				if curStyle != "" && attr(t, "display") == "false" {
					hiddenStyle[curStyle] = true
				}
			case "table":
				sh := &Sheet{Name: attr(t, "name"), Hidden: hiddenStyle[attr(t, "style-name")]}
				b = &builder{sheet: sh, cells: &cells}
				merges, hiddenCols = nil, map[int]bool{}
				colIdx, rowIdx = 0, 0
			case "table-column":
				n := repeat(t, "number-columns-repeated")
				if hiddenVisibility(attr(t, "visibility")) {
					for i := 0; i < n && colIdx+i < maxColumn; i++ {
						hiddenCols[colIdx+i] = true
					}
				}
				colIdx += n
			case "table-row":
				row, colIdx = nil, 0
				rowHidden = hiddenVisibility(attr(t, "visibility"))
				rowRepeat = repeat(t, "number-rows-repeated")
			case "table-cell", "covered-table-cell":
				if b == nil {
					continue
				}
				cell, err := odsCell(dec, t)
				if err != nil {
					return nil, err
				}
				n := repeat(t, "number-columns-repeated")
				if cell.Kind == Empty {
					colIdx += n
					break
				}
				if sp, rs := repeat(t, "number-columns-spanned"), repeat(t, "number-rows-spanned"); sp > 1 || rs > 1 {
					merges = append(merges, merge{rowIdx, colIdx, rowIdx + rs - 1, colIdx + sp - 1})
				}
				for i := 0; i < min(n, maxRepeatedCell); i++ {
					if !hiddenCols[colIdx+i] && colIdx+i < maxColumn {
						row = setCell(row, colIdx+i, cell)
					}
				}
				colIdx += n
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "style":
				curStyle = ""
			case "table-row":
				if b == nil {
					continue
				}
				if !rowHidden {
					if isBlank(row) {
						b.addBlank() // a million empty repeated rows are one separator
					} else {
						for i := 0; i < min(rowRepeat, 1000) && !b.full(); i++ {
							b.add(rowIdx+1+i, row)
						}
					}
				}
				rowIdx += rowRepeat
			case "table":
				endTable()
			}
		}
	}
	endTable()
	if len(wb.Sheets) == 0 {
		return nil, errors.New("no sheets in content.xml")
	}
	return wb, nil
}

func isBlank(row []Cell) bool {
	for _, c := range row {
		if c.Kind != Empty {
			return false
		}
	}
	return true
}

// odsCell reads one cell element up to its end tag.
func odsCell(dec *xml.Decoder, se xml.StartElement) (Cell, error) {
	typ := attr(se, "value-type")
	var text strings.Builder
	pDepth, paragraphs := 0, 0
	for depth := 1; depth > 0; {
		tok, err := dec.Token()
		if err != nil {
			return Cell{}, fmt.Errorf("content.xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch t.Name.Local {
			case "p":
				if pDepth == 0 && paragraphs > 0 {
					text.WriteByte('\n')
				}
				pDepth++
				paragraphs++
			case "s": // text:s, a run of spaces
				text.WriteString(strings.Repeat(" ", min(repeat(t, "c"), 100)))
			case "tab":
				text.WriteByte('\t')
			case "line-break":
				text.WriteByte('\n')
			}
		case xml.CharData:
			if pDepth > 0 {
				text.Write(t)
			}
		case xml.EndElement:
			depth--
			if t.Name.Local == "p" {
				pDepth--
			}
		}
	}
	switch typ {
	case "float", "currency":
		if v := attr(se, "value"); v != "" {
			return Cell{Number, numberText(v)}, nil
		}
	case "percentage":
		if v := attr(se, "value"); v != "" {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				return Cell{Number, numberText(strconv.FormatFloat(f*100, 'f', -1, 64)) + "%"}, nil
			}
		}
	case "date":
		if v := attr(se, "date-value"); v != "" {
			return Cell{Date, strings.Replace(v, "T00:00:00", "", 1)}, nil
		}
	case "time":
		if v := attr(se, "time-value"); v != "" {
			return Cell{Text, v}, nil
		}
	case "boolean":
		if attr(se, "boolean-value") == "true" {
			return Cell{Bool, "TRUE"}, nil
		}
		return Cell{Bool, "FALSE"}, nil
	}
	s := text.String()
	if v := attr(se, "string-value"); v != "" {
		s = v
	}
	if strings.HasPrefix(s, "#") && (strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") || s == "#N/A") {
		return Cell{Error, s}, nil
	}
	return textCell(s), nil
}
