package sheet

import (
	"fmt"
	"strings"

	"github.com/dbis-ilm/askyourdocs"
)

const (
	// maxColumnList is the longest column list that goes into the prefix of
	// every chunk. A wider table writes "Name: value" in each row instead.
	maxColumnList = 200
	// rowGroupSize bounds the text of one paragraph: rows are grouped so that
	// the chunker never splits a row.
	rowGroupSize = 600
)

// Paragraphs turns the workbook into index text. Sheets are pages: the page
// number is the position among the visible sheets. Hidden sheets are left out.
func (wb *Workbook) Paragraphs() []askyourdocs.Paragraph {
	type visible struct {
		sheet *Sheet
		page  int
	}
	var vis []visible
	for i := range wb.Sheets {
		if !wb.Sheets[i].Hidden {
			vis = append(vis, visible{&wb.Sheets[i], len(vis) + 1})
		}
	}
	if len(vis) == 0 {
		return nil
	}

	var out []askyourdocs.Paragraph
	var overview []string
	for _, v := range vis {
		rows, cols := v.sheet.size()
		desc := "empty"
		if rows > 0 {
			desc = fmt.Sprintf("%d rows × %d columns", rows, cols)
		}
		overview = append(overview, fmt.Sprintf("%d %s (%s)", v.page, v.sheet.Name, desc))
	}
	out = append(out, askyourdocs.Paragraph{
		Text: fmt.Sprintf("%d sheets: %s", len(vis), strings.Join(overview, "; ")),
	})
	for _, v := range vis {
		out = append(out, v.sheet.paragraphs(v.page)...)
	}
	return out
}

// size returns the number of non-empty rows and the widest row.
func (s *Sheet) size() (rows, cols int) {
	for _, r := range s.Rows {
		if !isBlank(r) {
			rows++
			cols = max(cols, len(r))
		}
	}
	return
}

// block is a run of non-empty rows, with its position in the sheet.
type block struct {
	row0, col0 int // zero-based origin
	rows       [][]Cell
}

func (s *Sheet) blocks() []block {
	var out []block
	start := -1
	flush := func(end int) {
		if start < 0 {
			return
		}
		out = append(out, trimColumns(start, s.Rows[start:end]))
		start = -1
	}
	for i, r := range s.Rows {
		if isBlank(r) {
			flush(i)
		} else if start < 0 {
			start = i
		}
	}
	flush(len(s.Rows))
	return out
}

// trimColumns drops leading and trailing columns that are empty in all rows.
func trimColumns(row0 int, rows [][]Cell) block {
	lo, hi := maxColumn, -1
	for _, r := range rows {
		for c, cell := range r {
			if cell.Kind != Empty {
				lo, hi = min(lo, c), max(hi, c)
			}
		}
	}
	b := block{row0: row0, col0: lo}
	for _, r := range rows {
		cut := make([]Cell, hi-lo+1)
		for c := lo; c <= hi && c < len(r); c++ {
			cut[c-lo] = r[c]
		}
		b.rows = append(b.rows, cut)
	}
	return b
}

func (s *Sheet) paragraphs(page int) []askyourdocs.Paragraph {
	var out []askyourdocs.Paragraph
	for _, b := range s.blocks() {
		out = append(out, b.paragraphs(s.Name, page)...)
	}
	if s.Truncated {
		out = append(out, askyourdocs.Paragraph{
			Text:       fmt.Sprintf("Only the beginning of sheet %q is indexed; it is longer than the limit.", s.Name),
			PageNum:    page,
			Breadcrumb: s.Name,
		})
	}
	return out
}

// paragraphs writes one table: a heading that starts the section, then the
// rows in groups. The breadcrumb (sheet, range, columns) is repeated by the
// chunker on every chunk, which carries the column names into each of them.
func (b block) paragraphs(sheet string, page int) []askyourdocs.Paragraph {
	rows := b.rows
	width := len(rows[0])
	where := fmt.Sprintf("%s!%s%d:%s%d", sheet, colName(b.col0), b.row0+1, colName(b.col0+width-1), b.row0+len(rows))

	// A banner alone in its block (a merged title row) is one value, not one
	// per merged column.
	if len(rows) == 1 && width > 1 && distinct(rows[0]) == 1 {
		rows = [][]Cell{rows[0][:1]}
	}

	// Title rows: a lone cell above a row with several cells.
	title := ""
	for len(rows) >= 3 && distinct(rows[0]) == 1 && distinct(rows[1]) > 1 && len(title) < 200 {
		title += " " + firstFilled(rows[0])
		rows = rows[1:]
		b.row0++
	}
	title = strings.TrimSpace(title)

	var header []string
	hasHeader := len(rows) >= 2 && isHeader(rows[0])
	if hasHeader {
		for c, cell := range rows[0] {
			if cell.Kind == Empty {
				header = append(header, colName(b.col0+c))
			} else {
				header = append(header, oneLine(cell.Value))
			}
		}
		rows = rows[1:]
	} else {
		for c := 0; c < width; c++ {
			header = append(header, "Column "+colName(b.col0+c))
		}
	}

	crumb := where
	if title != "" {
		crumb = title + " > " + crumb
	}
	named := hasHeader && len(strings.Join(header, " | ")) > maxColumnList
	if hasHeader && !named {
		crumb += " > Columns: " + strings.Join(header, " | ")
	}
	out := []askyourdocs.Paragraph{{Text: crumb, PageNum: page, Heading: true, Breadcrumb: crumb}}

	var group strings.Builder
	flush := func() {
		if group.Len() > 0 {
			out = append(out, askyourdocs.Paragraph{Text: group.String(), PageNum: page, Breadcrumb: crumb})
			group.Reset()
		}
	}
	for _, r := range rows {
		line := rowText(r, header, named)
		if group.Len() > 0 && group.Len()+len(line) > rowGroupSize {
			flush()
		}
		if group.Len() > 0 {
			group.WriteByte('\n')
		}
		group.WriteString(line)
	}
	flush()
	return out
}

// rowText writes a row as "a | b | c" (empty cells keep their place) or, for
// wide tables, as "Name: a | Other: c" without the empty cells.
func rowText(r []Cell, header []string, named bool) string {
	parts := make([]string, 0, len(header))
	for c := range header {
		v := ""
		if c < len(r) {
			v = oneLine(r[c].Value)
		}
		switch {
		case !named:
			parts = append(parts, v)
		case v != "":
			parts = append(parts, header[c]+": "+v)
		}
	}
	return strings.Join(parts, " | ")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func filled(r []Cell) (n int) {
	for _, c := range r {
		if c.Kind != Empty {
			n++
		}
	}
	return
}

// distinct counts the different non-empty values of a row; a merged banner
// repeats one value across its span.
func distinct(r []Cell) int {
	seen := map[string]bool{}
	for _, c := range r {
		if c.Kind != Empty {
			seen[c.Value] = true
		}
	}
	return len(seen)
}

func firstFilled(r []Cell) string {
	for _, c := range r {
		if c.Kind != Empty {
			return oneLine(c.Value)
		}
	}
	return ""
}

// isHeader reports whether a block's first row looks like column names: at
// least two cells, all text, no repeats.
func isHeader(r []Cell) bool {
	if filled(r) < 2 {
		return false
	}
	seen := map[string]bool{}
	for _, c := range r {
		switch c.Kind {
		case Empty:
		case Text:
			k := strings.ToLower(oneLine(c.Value))
			if seen[k] {
				return false
			}
			seen[k] = true
		default:
			return false
		}
	}
	return true
}
