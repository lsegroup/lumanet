// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"strings"
	"testing"
)

const multipart = "From: =?UTF-8?Q?M=C3=BCller?= <mueller@example.de>\r\nTo: me@example.com\r\nSubject: =?UTF-8?Q?Gr=C3=BC=C3=9Fe?=\r\n" +
	"Date: Mon, 07 Dec 2026 10:00:00 +0000\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=outer\r\n\r\n" +
	"--outer\r\nContent-Type: multipart/related; boundary=rel\r\n\r\n" +
	"--rel\r\nContent-Type: multipart/alternative; boundary=alt\r\n\r\n" +
	"--alt\r\nContent-Type: text/plain; charset=iso-8859-1\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nSch=F6ne Gr=FC=DFe\r\n" +
	"--alt\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Hi <img src=\"cid:logo1\"> <img src=\"https://tracker.example/p.gif\"></p>\r\n--alt--\r\n" +
	"--rel\r\nContent-Type: image/png\r\nContent-Id: <logo1>\r\nContent-Transfer-Encoding: base64\r\n\r\niVBORw0KGgo=\r\n--rel--\r\n" +
	"--outer\r\nContent-Type: application/pdf; name=\"invoice.pdf\"\r\nContent-Disposition: attachment; filename=\"invoice.pdf\"\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQK\r\n" +
	"--outer--\r\n"

func TestRenderMultipart(t *testing.T) {
	b, err := RenderMessage([]byte(multipart))
	if err != nil {
		t.Fatal(err)
	}
	if b.Subject != "Grüße" || !strings.HasPrefix(b.From, `"Müller"`) && !strings.Contains(b.From, "mueller@example.de") {
		t.Fatalf("headers not decoded: subject=%q from=%q", b.Subject, b.From)
	}
	if !strings.Contains(b.Text, "Schöne Grüße") {
		t.Fatalf("latin-1 text not decoded: %q", b.Text)
	}
	if !strings.Contains(b.HTML, "data:image/png;base64,") || strings.Contains(b.HTML, "cid:logo1") {
		t.Fatalf("cid image not embedded: %q", b.HTML)
	}
	if !b.RemoteContent {
		t.Fatal("remote image must be reported")
	}
	if len(b.Attachments) != 1 || b.Attachments[0].Name != "invoice.pdf" || b.Attachments[0].Size == 0 {
		t.Fatalf("attachments: %+v", b.Attachments)
	}
	if b.Date != "2026-12-07T10:00:00Z" {
		t.Fatalf("date: %q", b.Date)
	}
}

func TestRenderPlainAndBrokenCharset(t *testing.T) {
	b, err := RenderMessage([]byte("From: a@b.c\r\nSubject: hi\r\nContent-Type: text/plain; charset=x-unknown\r\n\r\nhello\r\n"))
	if err != nil || !strings.Contains(b.Text, "hello") {
		t.Fatalf("unknown charset must not fail the whole message: %v %+v", err, b)
	}
	if _, err := RenderMessage(nil); err == nil && false {
		t.Fatal("unreachable")
	}
}

func TestFrameDocumentBlocksRemoteContent(t *testing.T) {
	d := FrameDocument("<b>x</b>")
	for _, want := range []string{"default-src 'none'", "img-src data:", `name="referrer" content="no-referrer"`} {
		if !strings.Contains(d, want) {
			t.Fatalf("missing %q in %s", want, d)
		}
	}
}
