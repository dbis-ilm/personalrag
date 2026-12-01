package ingest

import (
	"fmt"
	"html"
	"strings"

	"github.com/dbis-ilm/personalrag/internal/ingest/sheet"
)

// Spreadsheets are read by package sheet. The source panel shows the same
// cells the index text is made of: hidden sheets, rows and columns are in
// neither.

func isSpreadsheet(ext string) bool { return ext == ".xlsx" || ext == ".xlsm" || ext == ".ods" }

func readSpreadsheet(path string) (*sheet.Workbook, error) {
	if strings.EqualFold(pathExt(path), ".ods") {
		return sheet.ReadODS(path)
	}
	return sheet.ReadXLSX(path)
}

// renderSheets writes every visible sheet as a table; each row carries its
// sheet row number in data-row.
func renderSheets(wb *sheet.Workbook) string {
	var b strings.Builder
	for _, s := range wb.Sheets {
		if s.Hidden {
			continue
		}
		b.WriteString(`<section class="sheet">`)
		fmt.Fprintf(&b, "<h1>%s</h1>", html.EscapeString(s.Name))
		width := 0
		for _, r := range s.Rows {
			width = max(width, len(r))
		}
		if width > 0 {
			b.WriteString(`<table class="doc-table"><tbody>`)
			for i, r := range s.Rows {
				if s.RowNums[i] == 0 {
					continue // blank separator, not a row of the file
				}
				fmt.Fprintf(&b, `<tr data-row="%d">`, s.RowNums[i])
				for c := 0; c < width; c++ {
					v := ""
					if c < len(r) {
						v = clean(r[c].Value)
					}
					fmt.Fprintf(&b, "<td>%s</td>", html.EscapeString(v))
				}
				b.WriteString("</tr>")
			}
			b.WriteString("</tbody></table>")
		}
		if s.Truncated {
			fmt.Fprintf(&b, `<p class="doc-more">… %d+</p>`, sheet.MaxRows)
		}
		b.WriteString("</section>")
	}
	return b.String()
}
