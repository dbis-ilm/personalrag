package ingest

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/dbis-ilm/askyourdocs"
)

// Office formats (PowerPoint, Excel, OpenDocument text) are read here, not
// in askyourdocs. One pass over a file yields both the paragraphs to index
// and an HTML view of the document for the source panel. Both come from the
// same text, so the panel can always find a cited passage in the view.

// Limits against oversized or hostile archives.
const (
	maxXMLBytes   = 64 << 20 // one XML part, uncompressed
	maxSheetRows  = 20000    // rows read per sheet
	maxSheetCols  = 200      // columns read per row
	maxCellRepeat = 50       // OpenDocument repeated cells/rows that hold text
)

// isOffice reports whether ext is read by this file.
func isOffice(ext string) bool {
	switch ext {
	case ".pptx", ".xlsx", ".odt":
		return true
	}
	return false
}

// RendersHTML reports whether RenderHTML can show path. Other formats are
// rendered by the frontend from the file itself.
func RendersHTML(path string) bool { return isOffice(strings.ToLower(pathExt(path))) }

// RenderHTML returns the HTML view of an office document. All document text
// is escaped; the markup uses only a few fixed classes.
func RenderHTML(path string) (string, error) {
	b, err := readOffice(path)
	if err != nil {
		return "", err
	}
	return b.html.String(), nil
}

func extractOffice(path string) ([]askyourdocs.Paragraph, error) {
	b, err := readOffice(path)
	if err != nil {
		return nil, err
	}
	return b.paras, nil
}

func readOffice(path string) (*builder, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("not a valid %s file: %w", strings.ToUpper(strings.TrimPrefix(pathExt(path), ".")), err)
	}
	defer zr.Close()
	pkg := &pkg{files: map[string]*zip.File{}}
	for _, f := range zr.File {
		pkg.files[f.Name] = f
	}
	b := &builder{}
	switch strings.ToLower(pathExt(path)) {
	case ".odt":
		err = readODT(pkg, b)
	case ".pptx":
		err = readPPTX(pkg, b)
	case ".xlsx":
		err = readXLSX(pkg, b)
	default:
		err = fmt.Errorf("unsupported format: %s", pathExt(path))
	}
	if err != nil {
		return nil, err
	}
	b.closeList()
	return b, nil
}

func pathExt(p string) string { return path.Ext(strings.ReplaceAll(p, `\`, "/")) }

// ---------- builder: paragraphs and HTML side by side ----------

type builder struct {
	paras  []askyourdocs.Paragraph
	html   strings.Builder
	crumbs []string // heading path, index = level-1
	inList bool
	page   int // slide number for PowerPoint; 0 elsewhere
}

func (b *builder) breadcrumb() string {
	var parts []string
	for _, c := range b.crumbs {
		if c != "" {
			parts = append(parts, c)
		}
	}
	return strings.Join(parts, " > ")
}

func (b *builder) add(text string, heading bool) {
	b.paras = append(b.paras, askyourdocs.Paragraph{Text: text, PageNum: b.page, Heading: heading, Breadcrumb: b.breadcrumb()})
}

func (b *builder) raw(s string) { b.closeList(); b.html.WriteString(s) }

func (b *builder) closeList() {
	if b.inList {
		b.html.WriteString("</ul>")
		b.inList = false
	}
}

func (b *builder) heading(level int, text string) {
	text = clean(text)
	if text == "" {
		return
	}
	level = min(max(level, 1), 6)
	if len(b.crumbs) >= level {
		b.crumbs = b.crumbs[:level-1]
	}
	for len(b.crumbs) < level-1 {
		b.crumbs = append(b.crumbs, "")
	}
	b.crumbs = append(b.crumbs, text)
	b.add(text, true)
	b.raw(fmt.Sprintf("<h%d>%s</h%d>", level, html.EscapeString(text), level))
}

func (b *builder) para(text string, class string) {
	text = clean(text)
	if text == "" {
		return
	}
	b.add(text, false)
	b.raw(fmt.Sprintf("<p%s>%s</p>", classAttr(class), html.EscapeString(text)))
}

func (b *builder) item(text string, level int) {
	text = clean(text)
	if text == "" {
		return
	}
	b.add(text, false)
	if !b.inList {
		b.html.WriteString("<ul>")
		b.inList = true
	}
	fmt.Fprintf(&b.html, `<li class="lvl%d">%s</li>`, min(max(level, 0), 4), html.EscapeString(text))
}

// table adds rows; each non-empty row is one paragraph of its cells, in the
// order the HTML shows them. rowNums labels rows (spreadsheets); nil for none.
func (b *builder) table(rows [][]string, rowNums []int) {
	rows, rowNums = trimRows(rows, rowNums)
	if len(rows) == 0 {
		return
	}
	width := 0
	for _, r := range rows {
		width = max(width, len(r))
	}
	b.raw(`<table class="doc-table"><tbody>`)
	for i, r := range rows {
		var cells []string
		for _, c := range r {
			if c = clean(c); c != "" {
				cells = append(cells, c)
			}
		}
		if len(cells) > 0 {
			b.add(strings.Join(cells, " · "), false)
		}
		if rowNums != nil {
			fmt.Fprintf(&b.html, `<tr data-row="%d">`, rowNums[i])
		} else {
			b.html.WriteString("<tr>")
		}
		for j := 0; j < width; j++ {
			c := ""
			if j < len(r) {
				c = clean(r[j])
			}
			fmt.Fprintf(&b.html, "<td>%s</td>", html.EscapeString(c))
		}
		b.html.WriteString("</tr>")
	}
	b.html.WriteString("</tbody></table>")
}

// trimRows drops empty rows and the empty columns at the right edge.
func trimRows(rows [][]string, nums []int) ([][]string, []int) {
	var out [][]string
	var outNums []int
	for i, r := range rows {
		last := -1
		for j, c := range r {
			if strings.TrimSpace(c) != "" {
				last = j
			}
		}
		if last < 0 {
			continue
		}
		out = append(out, r[:last+1])
		if nums != nil {
			outNums = append(outNums, nums[i])
		}
	}
	return out, outNums
}

func classAttr(c string) string {
	if c == "" {
		return ""
	}
	return ` class="` + c + `"`
}

// clean collapses runs of white space.
func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

// ---------- package access ----------

type pkg struct{ files map[string]*zip.File }

var errMissingPart = errors.New("part missing")

func (p *pkg) open(name string) (io.ReadCloser, error) {
	f, ok := p.files[strings.TrimPrefix(name, "/")]
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, errMissingPart)
	}
	if f.UncompressedSize64 > maxXMLBytes {
		return nil, fmt.Errorf("%s is too large", name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(rc, maxXMLBytes), rc}, nil
}

func (p *pkg) decode(name string, v any) error {
	rc, err := p.open(name)
	if err != nil {
		return err
	}
	defer rc.Close()
	return xml.NewDecoder(rc).Decode(v)
}

// rels maps relationship IDs to part names, resolved against the part the
// relationships belong to (e.g. "ppt/presentation.xml").
func (p *pkg) rels(part string) (map[string]rel, error) {
	dir, file := path.Split(part)
	var doc struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Type   string `xml:"Type,attr"`
			Target string `xml:"Target,attr"`
			Mode   string `xml:"TargetMode,attr"`
		} `xml:"Relationship"`
	}
	if err := p.decode(dir+"_rels/"+file+".rels", &doc); err != nil {
		return nil, err
	}
	out := map[string]rel{}
	for _, r := range doc.Rels {
		if r.Mode == "External" {
			continue
		}
		target := r.Target
		if strings.HasPrefix(target, "/") {
			target = strings.TrimPrefix(target, "/")
		} else {
			target = path.Clean(dir + target)
		}
		out[r.ID] = rel{typ: r.Type, target: target}
	}
	return out, nil
}

type rel struct{ typ, target string }

// attr returns the value of the attribute with local name name.
func attr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// ---------- OpenDocument text (.odt) ----------

func readODT(p *pkg, b *builder) error {
	rc, err := p.open("content.xml")
	if err != nil {
		return err
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	listDepth := 0
	inBody := false
	headingStyles := map[string]int{} // automatic paragraph styles based on a heading style
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "text":
				if t.Name.Space == odfOffice {
					inBody = true
				}
			case "style":
				if lvl := odtHeadingLevel(attr(t, "parent-style-name"), attr(t, "default-outline-level")); lvl > 0 {
					headingStyles[attr(t, "name")] = lvl
				}
			case "h":
				level, _ := strconv.Atoi(attr(t, "outline-level"))
				s, err := odtText(d)
				if err != nil {
					return err
				}
				if inBody {
					b.heading(max(level, 1), s)
				}
			case "p":
				s, err := odtText(d)
				if err != nil {
					return err
				}
				if !inBody {
					continue
				}
				style := attr(t, "style-name")
				if lvl, ok := headingStyles[style]; ok {
					b.heading(lvl, s)
				} else if lvl := odtHeadingLevel(style, ""); lvl > 0 {
					b.heading(lvl, s)
				} else if listDepth > 0 {
					b.item(s, listDepth-1)
				} else {
					b.para(s, "")
				}
			case "list":
				listDepth++
			case "table":
				if !inBody {
					continue
				}
				rows, err := odtTable(d)
				if err != nil {
					return err
				}
				b.table(rows, nil)
			case "note", "tracked-changes", "sequence-decls", "variable-decls":
				if err := d.Skip(); err != nil {
					return err
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "list":
				listDepth = max(0, listDepth-1)
				if listDepth == 0 {
					b.closeList()
				}
			case "text":
				if t.Name.Space == odfOffice {
					inBody = false
				}
			}
		}
	}
}

const odfOffice = "urn:oasis:names:tc:opendocument:xmlns:office:1.0"

// odtHeadingLevel recognizes heading paragraph styles: an explicit outline
// level, or the built-in "Heading N" and "Title" styles ("Heading_20_1" in
// the file).
func odtHeadingLevel(style, outline string) int {
	if n, err := strconv.Atoi(outline); err == nil && n > 0 {
		return n
	}
	name := strings.ReplaceAll(style, "_20_", " ")
	switch {
	case name == "Title":
		return 1
	case strings.HasPrefix(name, "Heading "):
		if n, err := strconv.Atoi(strings.TrimPrefix(name, "Heading ")); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// odtText collects the inline text of the element just started, up to its
// end: spans, links, spaces (text:s), tabs and line breaks. Nested
// paragraphs (in frames or cells) are separated by a space; notes are left
// out.
func odtText(d *xml.Decoder) (string, error) {
	var sb strings.Builder
	depth := 1
	for depth > 0 {
		tok, err := d.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			sb.Write(t)
		case xml.StartElement:
			switch t.Name.Local {
			case "s":
				n, _ := strconv.Atoi(attr(t, "c"))
				sb.WriteString(strings.Repeat(" ", min(max(n, 1), 100)))
			case "tab", "line-break":
				sb.WriteByte(' ')
			case "note", "annotation", "deletion":
				if err := d.Skip(); err != nil {
					return "", err
				}
				continue
			}
			depth++
		case xml.EndElement:
			depth--
			if t.Name.Local == "p" || t.Name.Local == "h" {
				sb.WriteByte(' ')
			}
		}
	}
	return sb.String(), nil
}

// odtTable reads the rows of the table element just started. Repeated
// cells and rows count once unless they hold text.
func odtTable(d *xml.Decoder) ([][]string, error) {
	var rows [][]string
	var row []string
	depth := 1
	for depth > 0 {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "table-row":
				row = nil
				depth++
			case "table-cell", "covered-table-cell":
				s, err := odtText(d)
				if err != nil {
					return nil, err
				}
				n, _ := strconv.Atoi(attr(t, "number-columns-repeated"))
				// Empty repeats pad rows to the sheet width; only text repeats.
				if strings.TrimSpace(s) == "" {
					n = 1
				} else {
					n = min(max(n, 1), maxCellRepeat)
				}
				for i := 0; i < n && len(row) < maxSheetCols; i++ {
					row = append(row, s)
				}
			case "table":
				// Nested tables are flattened into the current cell's row.
				depth++
			default:
				depth++
			}
		case xml.EndElement:
			depth--
			if t.Name.Local == "table-row" {
				rows = append(rows, row)
			}
		}
	}
	return rows, nil
}

// ---------- PowerPoint (.pptx) ----------

func readPPTX(p *pkg, b *builder) error {
	const presentation = "ppt/presentation.xml"
	var pres struct {
		Slides []struct {
			RID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sldIdLst>sldId"`
	}
	if err := p.decode(presentation, &pres); err != nil {
		return err
	}
	rels, err := p.rels(presentation)
	if err != nil {
		return err
	}
	for i, s := range pres.Slides {
		r, ok := rels[s.RID]
		if !ok {
			continue
		}
		n := i + 1
		b.page = n
		b.crumbs = nil
		fmt.Fprintf(&b.html, `<section class="slide" data-slide="%d">`, n)
		if err := pptxSlide(p, r.target, b, false); err != nil {
			return fmt.Errorf("slide %d: %w", n, err)
		}
		// Speaker notes belong to the slide.
		if srels, err := p.rels(r.target); err == nil {
			for _, sr := range srels {
				if strings.HasSuffix(sr.typ, "/notesSlide") {
					b.raw(`<aside class="slide-notes">`)
					if err := pptxSlide(p, sr.target, b, true); err != nil {
						return fmt.Errorf("notes of slide %d: %w", n, err)
					}
					b.raw(`</aside>`)
				}
			}
		}
		b.raw("</section>")
	}
	b.page = 0
	return nil
}

// pptxSlide reads the text of a slide (or, with notes, the body of a notes
// page) in document order: titles become headings, other text paragraphs,
// tables tables.
func pptxSlide(p *pkg, part string, b *builder, notes bool) error {
	rc, err := p.open(part)
	if err != nil {
		return err
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	type shape struct{ ph string }
	var stack []shape
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "sp":
				stack = append(stack, shape{})
			case "ph":
				if len(stack) > 0 {
					stack[len(stack)-1].ph = attr(t, "type")
					if stack[len(stack)-1].ph == "" {
						stack[len(stack)-1].ph = "body"
					}
				}
			case "tbl":
				if notes {
					continue
				}
				rows, err := pptxTable(d)
				if err != nil {
					return err
				}
				b.table(rows, nil)
			case "txBody":
				ph := ""
				if len(stack) > 0 {
					ph = stack[len(stack)-1].ph
				}
				if notes && ph != "body" {
					if err := d.Skip(); err != nil {
						return err
					}
					continue
				}
				paras, err := drawingParas(d)
				if err != nil {
					return err
				}
				title := ph == "title" || ph == "ctrTitle"
				if title && !notes {
					var parts []string
					for _, dp := range paras {
						parts = append(parts, dp.text)
					}
					b.heading(1, strings.Join(parts, " "))
					continue
				}
				for _, dp := range paras {
					// Body placeholders inherit bullets from the slide master.
					if !notes && !dp.noBullet && (dp.bullet || ph == "body") {
						b.item(dp.text, dp.level)
					} else {
						b.closeList()
						b.para(dp.text, "")
					}
				}
				b.closeList()
			}
		case xml.EndElement:
			if t.Name.Local == "sp" && len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
}

type drawingPara struct {
	text     string
	level    int
	bullet   bool // explicit bullet or numbering
	noBullet bool // bullets switched off (a:buNone)
}

// drawingParas reads the a:p paragraphs of the text body just started.
func drawingParas(d *xml.Decoder) ([]drawingPara, error) {
	var out []drawingPara
	var cur *drawingPara
	var sb strings.Builder
	inText := false
	depth := 1
	for depth > 0 {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch t.Name.Local {
			case "p":
				cur = &drawingPara{}
				sb.Reset()
			case "pPr":
				if cur != nil {
					cur.level, _ = strconv.Atoi(attr(t, "lvl"))
				}
			case "buChar", "buAutoNum":
				if cur != nil {
					cur.bullet = true
				}
			case "buNone":
				if cur != nil {
					cur.noBullet = true
				}
			case "t":
				inText = true
			case "br":
				sb.WriteByte(' ')
			}
		case xml.CharData:
			if inText {
				sb.Write(t)
			}
		case xml.EndElement:
			depth--
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				if cur != nil {
					cur.text = sb.String()
					out = append(out, *cur)
					cur = nil
				}
			}
		}
	}
	return out, nil
}

// pptxTable reads the rows of the a:tbl just started.
func pptxTable(d *xml.Decoder) ([][]string, error) {
	var rows [][]string
	depth := 1
	for depth > 0 {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "tr":
				rows = append(rows, nil)
				depth++
			case "txBody":
				paras, err := drawingParas(d)
				if err != nil {
					return nil, err
				}
				var parts []string
				for _, p := range paras {
					parts = append(parts, p.text)
				}
				if len(rows) > 0 {
					rows[len(rows)-1] = append(rows[len(rows)-1], strings.Join(parts, " "))
				}
			default:
				depth++
			}
		case xml.EndElement:
			depth--
		}
	}
	return rows, nil
}

// ---------- Excel (.xlsx) ----------

func readXLSX(p *pkg, b *builder) error {
	const workbook = "xl/workbook.xml"
	var wb struct {
		Pr struct {
			Date1904 string `xml:"date1904,attr"`
		} `xml:"workbookPr"`
		Sheets []struct {
			Name  string `xml:"name,attr"`
			State string `xml:"state,attr"`
			RID   string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := p.decode(workbook, &wb); err != nil {
		return err
	}
	rels, err := p.rels(workbook)
	if err != nil {
		return err
	}
	shared, styles := []string{}, &xlsxStyles{}
	for _, r := range rels {
		switch {
		case strings.HasSuffix(r.typ, "/sharedStrings"):
			if shared, err = xlsxShared(p, r.target); err != nil {
				return err
			}
		case strings.HasSuffix(r.typ, "/styles"):
			if styles, err = xlsxReadStyles(p, r.target); err != nil {
				return err
			}
		}
	}
	date1904 := wb.Pr.Date1904 == "1" || wb.Pr.Date1904 == "true"
	for _, s := range wb.Sheets {
		r, ok := rels[s.RID]
		if !ok || s.State == "hidden" || s.State == "veryHidden" {
			continue
		}
		rows, nums, more, err := xlsxSheet(p, r.target, shared, styles, date1904)
		if err != nil {
			return fmt.Errorf("sheet %q: %w", s.Name, err)
		}
		b.crumbs = nil
		b.raw(`<section class="sheet">`)
		b.heading(1, s.Name)
		b.table(rows, nums)
		if more {
			b.raw(fmt.Sprintf(`<p class="doc-more">… %d+</p>`, maxSheetRows))
		}
		b.raw("</section>")
	}
	return nil
}

func xlsxShared(p *pkg, part string) ([]string, error) {
	rc, err := p.open(part)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	var out []string
	var sb strings.Builder
	inSI, inT, skip := false, false, 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				sb.Reset()
			case "t":
				inT = true
			case "rPh", "phoneticPr": // phonetic guides repeat the text
				skip++
			}
		case xml.CharData:
			if inSI && inT && skip == 0 {
				sb.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				out = append(out, sb.String())
				inSI = false
			case "t":
				inT = false
			case "rPh", "phoneticPr":
				skip--
			}
		}
	}
}

// xlsxStyles knows which cell styles format numbers as dates or times.
type xlsxStyles struct{ dateStyle []bool }

func xlsxReadStyles(p *pkg, part string) (*xlsxStyles, error) {
	var doc struct {
		NumFmts []struct {
			ID   int    `xml:"numFmtId,attr"`
			Code string `xml:"formatCode,attr"`
		} `xml:"numFmts>numFmt"`
		Xfs []struct {
			NumFmtID int `xml:"numFmtId,attr"`
		} `xml:"cellXfs>xf"`
	}
	if err := p.decode(part, &doc); err != nil {
		return nil, err
	}
	custom := map[int]bool{}
	for _, f := range doc.NumFmts {
		custom[f.ID] = isDateFormat(f.Code)
	}
	st := &xlsxStyles{dateStyle: make([]bool, len(doc.Xfs))}
	for i, xf := range doc.Xfs {
		id := xf.NumFmtID
		if v, ok := custom[id]; ok {
			st.dateStyle[i] = v
		} else {
			st.dateStyle[i] = (id >= 14 && id <= 22) || (id >= 45 && id <= 47)
		}
	}
	return st, nil
}

// isDateFormat tells date/time format codes from number formats: outside
// quoted text, escapes and [..] sections, a date or time code has y, m, d,
// h or s.
func isDateFormat(code string) bool {
	var sb strings.Builder
	quoted, bracket := false, false
	for i := 0; i < len(code); i++ {
		c := code[i]
		switch {
		case quoted:
			quoted = c != '"'
		case bracket:
			bracket = c != ']'
		case c == '"':
			quoted = true
		case c == '[':
			bracket = true
		case c == '\\' || c == '_' || c == '*':
			i++
		default:
			sb.WriteByte(c)
		}
	}
	return strings.ContainsAny(strings.ToLower(sb.String()), "ymdhs")
}

func (s *xlsxStyles) isDate(style string) bool {
	i, err := strconv.Atoi(style)
	return err == nil && i >= 0 && i < len(s.dateStyle) && s.dateStyle[i]
}

// xlsxSheet reads a worksheet's cells as rows of display text, with the
// sheet's row numbers. more is true when rows were cut at maxSheetRows.
func xlsxSheet(p *pkg, part string, shared []string, styles *xlsxStyles, date1904 bool) (rows [][]string, nums []int, more bool, err error) {
	rc, err := p.open(part)
	if err != nil {
		return nil, nil, false, err
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	var row []string
	rowNum := 0
	var cell struct {
		ref, typ, style string
		val, inline     strings.Builder
		inV, inT        bool
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return rows, nums, more, nil
		}
		if err != nil {
			return nil, nil, false, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				if len(rows) >= maxSheetRows {
					return rows, nums, true, nil
				}
				row = nil
				if n, err := strconv.Atoi(attr(t, "r")); err == nil {
					rowNum = n
				} else {
					rowNum++
				}
			case "c":
				cell.ref, cell.typ, cell.style = attr(t, "r"), attr(t, "t"), attr(t, "s")
				cell.val.Reset()
				cell.inline.Reset()
			case "v":
				cell.inV = true
			case "t":
				cell.inT = true
			}
		case xml.CharData:
			if cell.inV {
				cell.val.Write(t)
			} else if cell.inT {
				cell.inline.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				cell.inV = false
			case "t":
				cell.inT = false
			case "c":
				col := colIndex(cell.ref, len(row))
				if col >= maxSheetCols {
					continue
				}
				for len(row) <= col {
					row = append(row, "")
				}
				row[col] = cellText(cell.typ, cell.val.String(), cell.inline.String(), styles.isDate(cell.style), shared, date1904)
			case "row":
				rows = append(rows, row)
				nums = append(nums, rowNum)
			}
		}
	}
}

// colIndex turns a cell reference like "AB12" into a 0-based column; without
// one, the cell follows the previous.
func colIndex(ref string, next int) int {
	col := 0
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		col = col*26 + int(r-'A'+1)
		n++
	}
	if n == 0 || n > 3 {
		return next
	}
	return col - 1
}

func cellText(typ, v, inline string, date bool, shared []string, date1904 bool) string {
	switch typ {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || i < 0 || i >= len(shared) {
			return ""
		}
		return shared[i]
	case "inlineStr":
		return inline
	case "b":
		if strings.TrimSpace(v) == "1" {
			return "TRUE"
		}
		return "FALSE"
	case "str", "e":
		return v
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return v
	}
	if date {
		if s, ok := excelDate(f, date1904); ok {
			return s
		}
	}
	return formatNumber(f)
}

// formatNumber prints a number without binary noise (0.1+0.2 → 0.3).
func formatNumber(f float64) string {
	if r, err := strconv.ParseFloat(strconv.FormatFloat(f, 'g', 15, 64), 64); err == nil {
		f = r
	}
	if f != 0 && (math.Abs(f) >= 1e15 || math.Abs(f) < 1e-6) {
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// excelDate converts a serial date (days since 1899-12-30, or 1904-01-01).
func excelDate(serial float64, date1904 bool) (string, bool) {
	if serial < 0 || serial > 2958465 { // year 9999
		return "", false
	}
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	if date1904 {
		base = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	days := math.Floor(serial)
	secs := math.Round((serial - days) * 86400)
	t := base.AddDate(0, 0, int(days)).Add(time.Duration(secs) * time.Second)
	switch {
	case days == 0 && !date1904:
		return t.Format("15:04:05"), true
	case secs == 0:
		return t.Format("2006-01-02"), true
	default:
		return t.Format("2006-01-02 15:04"), true
	}
}
