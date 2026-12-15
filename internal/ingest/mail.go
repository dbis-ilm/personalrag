package ingest

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"os"
	"strings"

	"golang.org/x/text/encoding/htmlindex"

	"github.com/dbis-ilm/askyourdocs"
)

// E-mail (.eml, RFC 5322 with MIME) is read into the same builder as the
// office formats: the subject is the heading, the header lines and the body
// paragraphs follow. Attachments are not read; their names are listed.

const (
	maxMailBytes = 64 << 20 // whole message
	maxMailDepth = 8        // nested multipart
)

func isMail(ext string) bool { return ext == ".eml" }

func readMail(path string) (*builder, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	msg, err := mail.ReadMessage(io.LimitReader(f, maxMailBytes))
	if err != nil {
		return nil, fmt.Errorf("not a valid .eml file: %w", err)
	}
	dec := new(mime.WordDecoder)
	dec.CharsetReader = charsetReader
	header := func(k string) string {
		v, err := dec.DecodeHeader(msg.Header.Get(k))
		if err != nil {
			v = msg.Header.Get(k)
		}
		return clean(v)
	}

	b := &builder{}
	b.heading(1, header("Subject"))
	var meta []string
	for _, h := range [][2]string{{"From", "From"}, {"To", "To"}, {"Cc", "Cc"}, {"Date", "Date"}} {
		if v := header(h[0]); v != "" {
			meta = append(meta, h[1]+": "+v)
		}
	}
	if len(meta) > 0 {
		b.para(strings.Join(meta, " · "), "")
	}

	var attachments []string
	body, err := mailBody(msg.Header.Get("Content-Type"), msg.Header.Get("Content-Transfer-Encoding"), msg.Body, &attachments, 0)
	if err != nil {
		return nil, err
	}
	for _, p := range body {
		if p.Heading {
			b.heading(2, p.Text)
		} else {
			b.para(p.Text, "")
		}
	}
	if len(attachments) > 0 {
		b.para("Attachments: "+strings.Join(attachments, ", "), "")
	}
	b.closeList()
	return b, nil
}

// mailBody returns the readable body of one MIME part: the plain text part
// of an alternative, else its HTML part, collecting attachment names.
func mailBody(contentType, encoding string, r io.Reader, attachments *[]string, depth int) ([]askyourdocs.Paragraph, error) {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || contentType == "" {
		mt, params = "text/plain", nil
	}
	if strings.HasPrefix(mt, "multipart/") {
		if depth >= maxMailDepth || params["boundary"] == "" {
			return nil, nil
		}
		mr := multipart.NewReader(r, params["boundary"])
		var plain, rich []askyourdocs.Paragraph
		for {
			p, err := mr.NextRawPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if name := attachmentName(p.Header.Get("Content-Disposition"), p.FileName()); name != "" {
				*attachments = append(*attachments, name)
				continue
			}
			paras, err := mailBody(p.Header.Get("Content-Type"), p.Header.Get("Content-Transfer-Encoding"), p, attachments, depth+1)
			if err != nil {
				return nil, err
			}
			partType, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
			switch {
			case partType == "text/html":
				rich = append(rich, paras...)
			default:
				plain = append(plain, paras...)
			}
		}
		if mt == "multipart/alternative" && len(plain) > 0 {
			return plain, nil
		}
		return append(plain, rich...), nil
	}
	if mt != "text/plain" && mt != "text/html" {
		return nil, nil // an inline image or file without a name
	}

	raw, err := io.ReadAll(io.LimitReader(decodeTransfer(r, encoding), maxMailBytes))
	if err != nil {
		return nil, err
	}
	text, err := toUTF8(raw, params["charset"])
	if err != nil {
		return nil, err
	}
	if mt == "text/html" {
		return askyourdocs.HTMLToStructuredText(strings.NewReader(text))
	}
	return plainParagraphs(text), nil
}

func attachmentName(disposition, fileName string) string {
	d, _, _ := mime.ParseMediaType(disposition)
	if fileName == "" && d != "attachment" {
		return ""
	}
	if fileName == "" {
		return "(unnamed)"
	}
	return clean(fileName)
}

func decodeTransfer(r io.Reader, encoding string) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	case "base64":
		return base64Reader(r)
	}
	return r
}

func toUTF8(raw []byte, charset string) (string, error) {
	r, err := charsetReader(charset, bytes.NewReader(raw))
	if err != nil {
		return string(raw), nil // unknown charset: show what is there
	}
	out, err := io.ReadAll(r)
	return string(out), err
}

func charsetReader(charset string, r io.Reader) (io.Reader, error) {
	if charset == "" || strings.EqualFold(charset, "utf-8") || strings.EqualFold(charset, "us-ascii") {
		return r, nil
	}
	enc, err := htmlindex.Get(charset)
	if err != nil {
		return nil, err
	}
	return enc.NewDecoder().Reader(r), nil
}

// plainParagraphs splits plain text at blank lines and joins the lines of a
// paragraph; quoted lines (">") stay on their own lines.
func plainParagraphs(text string) []askyourdocs.Paragraph {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var out []askyourdocs.Paragraph
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			out = append(out, askyourdocs.Paragraph{Text: strings.Join(cur, " ")})
			cur = nil
		}
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ">") {
			flush()
			if line != "" {
				out = append(out, askyourdocs.Paragraph{Text: line})
			}
			continue
		}
		cur = append(cur, line)
	}
	flush()
	return out
}

func base64Reader(r io.Reader) io.Reader {
	return base64.NewDecoder(base64.StdEncoding, &stripNewlines{r})
}

// stripNewlines drops the line breaks MIME puts into base64 text.
type stripNewlines struct{ r io.Reader }

func (s *stripNewlines) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	out := p[:0]
	for _, c := range p[:n] {
		if c != '\r' && c != '\n' {
			out = append(out, c)
		}
	}
	return len(out), err
}
