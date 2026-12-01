// Package sheet reads .xlsx and .ods files into a Workbook and turns it into
// paragraphs for the index. Formulas are never evaluated: the stored value
// counts. Macros, charts, images and external links are ignored.
package sheet

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Limits against files built to exhaust memory.
const (
	MaxRows         = 50_000    // rows kept per sheet
	MaxCells        = 1_000_000 // cells kept per workbook
	MaxUnpacked     = 500 << 20 // uncompressed bytes read from one file
	maxZipEntries   = 10_000
	maxMergeCells   = 10_000 // a merged range larger than this is not filled
	maxColumn       = 16_384 // last Excel column (XFD)
	maxRepeatedCell = 256    // copies of one non-empty ODS cell
)

// ErrEncrypted marks a password-protected file.
var ErrEncrypted = errors.New("the file is encrypted")

// Kind is the type of a cell value.
type Kind uint8

const (
	Empty Kind = iota
	Text
	Number
	Date
	Bool
	Error
)

// Cell is one value. Value is the text form: numbers without thousands
// separators, dates as ISO 8601, booleans as TRUE/FALSE.
type Cell struct {
	Kind  Kind
	Value string
}

// Sheet is one worksheet as a dense grid; short rows are padded on demand.
type Sheet struct {
	Name      string
	Hidden    bool
	Rows      [][]Cell
	RowNums   []int // sheet row number (1-based) of each row; 0 for a blank separator
	Truncated bool  // rows or cells beyond the limits were dropped
}

// Workbook is a parsed spreadsheet file.
type Workbook struct {
	Sheets []Sheet
}

// builder collects the rows of one sheet and enforces the limits shared by
// both parsers.
type builder struct {
	sheet *Sheet
	cells *int // cells kept in the workbook so far
}

// full reports whether no more rows are wanted.
func (b *builder) full() bool { return b.sheet.Truncated }

// add appends row number num (1-based), trimmed of trailing empty cells.
func (b *builder) add(num int, row []Cell) {
	if b.full() {
		return
	}
	for len(row) > 0 && row[len(row)-1].Kind == Empty {
		row = row[:len(row)-1]
	}
	if len(b.sheet.Rows) >= MaxRows || *b.cells+len(row) > MaxCells {
		b.sheet.Truncated = true
		return
	}
	*b.cells += len(row)
	b.sheet.Rows = append(b.sheet.Rows, row)
	b.sheet.RowNums = append(b.sheet.RowNums, num)
}

// addBlank appends an empty row (a separator between tables).
func (b *builder) addBlank() { b.add(0, nil) }

// merge describes a merged range, zero-based and inclusive.
type merge struct{ r0, c0, r1, c1 int }

// fillMerges repeats the value of each merged range's origin cell over the
// whole range, so every row and column of the span carries it.
func fillMerges(s *Sheet, merges []merge) {
	for _, m := range merges {
		if m.r1 < m.r0 || m.c1 < m.c0 || (m.r1-m.r0+1)*(m.c1-m.c0+1) > maxMergeCells {
			continue
		}
		if m.r0 >= len(s.Rows) || m.c0 >= len(s.Rows[m.r0]) {
			continue
		}
		v := s.Rows[m.r0][m.c0]
		if v.Kind == Empty {
			continue
		}
		for r := m.r0; r <= m.r1 && r < len(s.Rows); r++ {
			for len(s.Rows[r]) <= m.c1 {
				s.Rows[r] = append(s.Rows[r], Cell{})
			}
			for c := m.c0; c <= m.c1; c++ {
				if s.Rows[r][c].Kind == Empty {
					s.Rows[r][c] = v
				}
			}
		}
	}
}

// setCell stores c at column col of row, growing the row.
func setCell(row []Cell, col int, c Cell) []Cell {
	for len(row) <= col {
		row = append(row, Cell{})
	}
	row[col] = c
	return row
}

// colName returns the spreadsheet letters of a zero-based column: 0 is "A".
func colName(c int) string {
	var b []byte
	for c++; c > 0; c = (c - 1) / 26 {
		b = append([]byte{byte('A' + (c-1)%26)}, b...)
	}
	return string(b)
}

// parseRef splits a cell reference such as "AB12" into zero-based column and
// row. A reference without a row number gives row -1.
func parseRef(ref string) (col, row int, err error) {
	i := 0
	col = 0
	for ; i < len(ref); i++ {
		ch := ref[i]
		if ch >= 'a' && ch <= 'z' {
			ch -= 'a' - 'A'
		}
		if ch < 'A' || ch > 'Z' {
			break
		}
		col = col*26 + int(ch-'A'+1)
		if col > maxColumn {
			return 0, 0, fmt.Errorf("column out of range in %q", ref)
		}
	}
	if i == 0 {
		return 0, 0, fmt.Errorf("bad cell reference %q", ref)
	}
	if i == len(ref) {
		return col - 1, -1, nil
	}
	n, err := strconv.Atoi(ref[i:])
	if err != nil || n < 1 {
		return 0, 0, fmt.Errorf("bad cell reference %q", ref)
	}
	return col - 1, n - 1, nil
}

// numberText formats a stored number without float noise: Excel keeps 15
// significant digits, so 1200.5 may arrive as 1200.5000000000002.
func numberText(s string) string {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return strings.TrimSpace(s)
	}
	f, _ = strconv.ParseFloat(strconv.FormatFloat(f, 'g', 15, 64), 64)
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// percentText formats a stored fraction as a percentage with at most two
// decimals: a share such as 0.294712765021554 shows as 29.47%.
func percentText(f float64) string {
	f = math.Round(f*10000) / 100
	return strconv.FormatFloat(f, 'f', -1, 64) + "%"
}
