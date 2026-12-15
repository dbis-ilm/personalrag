package ingest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEML(t *testing.T) {
	msg := "From: =?UTF-8?Q?J=C3=BCrgen_M=C3=BCller?= <j@example.org>\r\n" +
		"To: club@example.org\r\nDate: Mon, 14 Dec 2026 10:00:00 +0100\r\n" +
		"Subject: =?UTF-8?B?UHJvdG9rb2xsIFbDvGhsZXI=?=\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=B\r\n\r\n" +
		"--B\r\nContent-Type: multipart/alternative; boundary=A\r\n\r\n" +
		"--A\r\nContent-Type: text/plain; charset=iso-8859-1\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" +
		"Der Beitrag steigt auf 60 =80.\r\n\r\nGr=FC=DFe\r\n" +
		"--A\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>HTML-only duplicate</p>\r\n--A--\r\n" +
		"--B\r\nContent-Type: application/pdf; name=plan.pdf\r\nContent-Disposition: attachment; filename=plan.pdf\r\n\r\nxx\r\n--B--\r\n"
	p := filepath.Join(t.TempDir(), "m.eml")
	if err := os.WriteFile(p, []byte(msg), 0o600); err != nil {
		t.Fatal(err)
	}
	paras, _, err := Extract(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(texts(paras), "\n")
	for _, want := range []string{"Protokoll Vühler", "Jürgen Müller", "Grüße", "60 €", "plan.pdf"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	if strings.Contains(all, "duplicate") {
		t.Errorf("html alternative should be skipped:\n%s", all)
	}
	if !Supported(p) || !RendersHTML(p) {
		t.Error("eml not supported")
	}
	if v, err := RenderHTML(p); err != nil || !strings.Contains(v, "Grüße") {
		t.Errorf("view: %v %s", err, v)
	}
}
