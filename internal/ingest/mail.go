package ingest

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html/charset"

	"github.com/dbis-ilm/askyourdocs"
)

// Apple Mail stores every message as one .emlx file: a line with the byte
// length of the message, the RFC 822 message itself, then a plist trailer
// with flags. Only the message is read. A ".partial.emlx" file lacks some
// parts (usually attachments, which are skipped anyway); its text is there.

const (
	maxMailBytes = 64 << 20 // message size we are willing to parse
	maxMailDepth = 8        // nesting of multipart containers
)

// isMail reports whether ext is an Apple Mail message.
func isMail(ext string) bool { return ext == ".emlx" }

func extractMail(path string) ([]askyourdocs.Paragraph, error) {
	raw, err := readEmlx(path)
	if err != nil {
		return nil, err
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	dec := new(mime.WordDecoder)
	dec.CharsetReader = charsetReader
	header := func(k string) string {
		v := msg.Header.Get(k)
		if d, err := dec.DecodeHeader(v); err == nil {
			v = d
		}
		return strings.TrimSpace(v)
	}

	subject := header("Subject")
	if subject == "" {
		subject = "(no subject)"
	}
	paras := []askyourdocs.Paragraph{{Text: subject, Heading: true}}
	var meta []string
	for _, h := range [][2]string{{"From", "From"}, {"To", "To"}, {"Cc", "Cc"}, {"Date", "Date"}} {
		if v := header(h[0]); v != "" {
			meta = append(meta, h[1]+": "+v)
		}
	}
	if len(meta) > 0 {
		paras = append(paras, askyourdocs.Paragraph{Text: strings.Join(meta, "\n")})
	}

	body, err := mailBody(textproto{msg.Header.Get("Content-Type"), msg.Header.Get("Content-Transfer-Encoding")}, msg.Body, 0)
	if err != nil {
		return nil, err
	}
	// A message without readable text (only attachments) still has a subject
	// and a sender worth finding.
	return append(paras, body...), nil
}

// MailDate returns the Date header of an .emlx message. It reads only the
// header block, so it is cheap enough for a whole mail archive. ok is false
// if the file cannot be read or has no valid Date. The file's modification
// time is no substitute: Mail.app rewrites files when it syncs or reindexes.
func MailDate(path string) (t time.Time, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 16<<10)
	if _, err := br.ReadString('\n'); err != nil { // the length line
		return time.Time{}, false
	}
	msg, err := mail.ReadMessage(br)
	if err != nil {
		return time.Time{}, false
	}
	t, err = msg.Header.Date()
	return t, err == nil
}

// readEmlx returns the RFC 822 part of an .emlx file.
func readEmlx(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	br := bufio.NewReader(io.LimitReader(f, maxMailBytes))
	line, err := br.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("not an emlx file: %w", err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n <= 0 {
		return nil, errors.New("not an emlx file: missing length line")
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(br, buf); err != nil {
		return nil, fmt.Errorf("truncated emlx file: %w", err)
	}
	return buf, nil
}

type textproto struct{ contentType, encoding string }

// mailBody returns the readable text of one MIME entity: the text/plain part
// of an alternative, else the HTML converted to text. Attachments are
// skipped.
func mailBody(h textproto, r io.Reader, depth int) ([]askyourdocs.Paragraph, error) {
	mt, params, err := mime.ParseMediaType(h.contentType)
	if err != nil || h.contentType == "" {
		mt, params = "text/plain", map[string]string{}
	}
	switch {
	case strings.HasPrefix(mt, "multipart/"):
		if depth >= maxMailDepth || params["boundary"] == "" {
			return nil, nil
		}
		mr := multipart.NewReader(r, params["boundary"])
		var plain, rich []askyourdocs.Paragraph
		var mixed []askyourdocs.Paragraph
		for {
			p, err := mr.NextRawPart()
			if err != nil {
				break // io.EOF or a broken tail: keep what was read
			}
			if strings.EqualFold(partDisposition(p.Header.Get("Content-Disposition")), "attachment") {
				continue
			}
			sub, err := mailBody(textproto{p.Header.Get("Content-Type"), p.Header.Get("Content-Transfer-Encoding")}, p, depth+1)
			if err != nil || len(sub) == 0 {
				continue
			}
			pmt, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
			switch {
			case mt == "multipart/alternative" && pmt == "text/html":
				rich = sub
			case mt == "multipart/alternative":
				plain = append(plain, sub...)
			default:
				mixed = append(mixed, sub...)
			}
		}
		if mt == "multipart/alternative" {
			if len(plain) > 0 {
				return plain, nil
			}
			return rich, nil
		}
		return mixed, nil
	case mt == "text/plain" || mt == "text/html":
		data, err := io.ReadAll(io.LimitReader(decodeTransfer(r, h.encoding), maxMailBytes))
		if err != nil {
			return nil, err
		}
		cr, err := charset.NewReaderLabel(params["charset"], bytes.NewReader(data))
		if err != nil {
			cr = bytes.NewReader(data) // unknown charset: take the bytes as they are
		}
		if mt == "text/html" {
			return askyourdocs.HTMLToStructuredText(cr)
		}
		return askyourdocs.ExtractTextParagraphs(cr, false)
	}
	return nil, nil // images, calendar items, attached files
}

func partDisposition(v string) string {
	d, _, _ := mime.ParseMediaType(v)
	return d
}

func decodeTransfer(r io.Reader, enc string) io.Reader {
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, r)
	}
	return r
}

func charsetReader(label string, r io.Reader) (io.Reader, error) {
	return charset.NewReaderLabel(label, r)
}
