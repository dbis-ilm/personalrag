package ingest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeEmlx(t *testing.T, name, msg string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	data := fmt.Sprintf("%d\n%s<?xml version=\"1.0\"?><plist></plist>\n", len(msg), msg)
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractEmlxAlternative(t *testing.T) {
	msg := "From: =?utf-8?q?J=C3=BCrgen?= <j@example.org>\r\nTo: a@example.org\r\nSubject: =?utf-8?q?K=C3=BCndigung?=\r\nDate: Mon, 1 Dec 2026 10:00:00 +0100\r\n" +
		"Content-Type: multipart/alternative; boundary=XX\r\n\r\n" +
		"--XX\r\nContent-Type: text/plain; charset=iso-8859-1\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nFrist ist 3 Monate zum Quartalsende, sch=F6n.\r\n" +
		"--XX\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>HTMLVERSION</p>\r\n--XX--\r\n"
	paras, _, err := Extract(context.Background(), writeEmlx(t, "1.emlx", msg))
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, p := range paras {
		all = append(all, p.Text)
	}
	s := strings.Join(all, "\n")
	for _, want := range []string{"Kündigung", "Jürgen", "Frist ist 3 Monate", "schön"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in %q", want, s)
		}
	}
	if strings.Contains(s, "HTMLVERSION") {
		t.Error("html used although plain text exists")
	}
}

func TestExtractEmlxHTMLAndAttachment(t *testing.T) {
	msg := "Subject: Angebot\r\nContent-Type: multipart/mixed; boundary=B\r\n\r\n" +
		"--B\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\nPHA+RGFzIEFuZ2Vib3QgYmV0cmFlZ3QgbmV0dG8gMTAwIEV1cm8uPC9wPg==\r\n" +
		"--B\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=a.pdf\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERi0=\r\n--B--\r\n"
	paras, _, err := Extract(context.Background(), writeEmlx(t, "2.emlx", msg))
	if err != nil {
		t.Fatal(err)
	}
	var s string
	for _, p := range paras {
		s += p.Text + "\n"
	}
	if !strings.Contains(s, "netto 100 Euro") || strings.Contains(s, "%PDF") {
		t.Errorf("got %q", s)
	}
}

// Mail.app marks a message ".partial" when an attachment is not downloaded;
// its text is usually there, so it is indexed like any other.
func TestPartialEmlxIndexed(t *testing.T) {
	if SkipFile("12.partial.emlx") || SkipFile("12.emlx") || !Supported("12.partial.emlx") {
		t.Error("partial emlx must be indexed")
	}
	p := writeEmlx(t, "12.partial.emlx", "From: a@b.de\r\nSubject: Rechnung\r\n\r\nBitte zahlen.\r\n")
	paras, err := extractMail(p)
	if err != nil || len(paras) < 3 || paras[0].Text != "Rechnung" {
		t.Fatalf("paras = %+v, err = %v", paras, err)
	}
}

func TestMailWithoutText(t *testing.T) {
	msg := "From: a@b.de\r\nSubject: Scan\r\nContent-Type: image/png\r\n\r\n\x89PNG\r\n"
	paras, err := extractMail(writeEmlx(t, "img.emlx", msg))
	if err != nil || len(paras) != 2 || paras[0].Text != "Scan" {
		t.Fatalf("want subject and sender only, got %+v, %v", paras, err)
	}
}

func TestMailDate(t *testing.T) {
	p := writeEmlx(t, "d.emlx", "From: a@b.de\r\nDate: Tue, 03 Mar 2020 10:00:00 +0100\r\nSubject: x\r\n\r\nBody\r\n")
	got, ok := MailDate(p)
	if !ok || !got.Equal(time.Date(2020, 3, 3, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("MailDate = %v, %v", got, ok)
	}
	for name, msg := range map[string]string{
		"nodate.emlx":  "From: a@b.de\r\nSubject: x\r\n\r\nBody\r\n",
		"baddate.emlx": "Date: gestern\r\nSubject: x\r\n\r\nBody\r\n",
	} {
		if _, ok := MailDate(writeEmlx(t, name, msg)); ok {
			t.Errorf("%s: want no date", name)
		}
	}
	if _, ok := MailDate(filepath.Join(t.TempDir(), "missing.emlx")); ok {
		t.Error("missing file: want no date")
	}
}
