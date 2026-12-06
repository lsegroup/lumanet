// SPDX-License-Identifier: Apache-2.0

package mimeutil

import "testing"

func msg(ct, body string) []byte {
	return []byte("From: a@b.c\nSubject: x\nMIME-Version: 1.0\nContent-Type: " + ct + "\n\n" + body)
}

func TestHasAttachment(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want bool
	}{
		{"plain text", []byte("From: a@b.c\nSubject: x\n\nhello\n"), false},
		{"alternative text+html", msg("multipart/alternative; boundary=b", "--b\nContent-Type: text/plain\n\nhi\n--b\nContent-Type: text/html\n\n<p>hi</p>\n--b--\n"), false},
		{"mixed with a pdf", msg("multipart/mixed; boundary=b", "--b\nContent-Type: text/plain\n\nsee file\n--b\nContent-Type: application/pdf; name=\"a.pdf\"\nContent-Disposition: attachment; filename=\"a.pdf\"\nContent-Transfer-Encoding: base64\n\nJVBERg==\n--b--\n"), true},
		{"attachment without a disposition header", msg("multipart/mixed; boundary=b", "--b\nContent-Type: text/plain\n\nx\n--b\nContent-Type: application/octet-stream; name=\"data.bin\"\n\nAAAA\n--b--\n"), true},
		{"html with an embedded cid image", msg("multipart/related; boundary=b", "--b\nContent-Type: text/html\n\n<img src=cid:x>\n--b\nContent-Type: image/png\nContent-Id: <x>\nContent-Transfer-Encoding: base64\n\niVBORw0K\n--b--\n"), false},
		{"signed message, signature part only", msg("multipart/signed; boundary=b; protocol=\"application/pgp-signature\"", "--b\nContent-Type: text/plain\n\nsigned\n--b\nContent-Type: application/pgp-signature\n\nSIG\n--b--\n"), false},
		{"forwarded message", msg("multipart/mixed; boundary=b", "--b\nContent-Type: text/plain\n\nfwd\n--b\nContent-Type: message/rfc822\n\nFrom: x@y.z\nSubject: old\n\nbody\n--b--\n"), true},
		{"text file attached", msg("multipart/mixed; boundary=b", "--b\nContent-Type: text/plain\n\nx\n--b\nContent-Type: text/plain; name=\"n.txt\"\nContent-Disposition: attachment; filename=\"n.txt\"\n\nnote\n--b--\n"), true},
		{"attachment nested in alternative/mixed", msg("multipart/mixed; boundary=o", "--o\nContent-Type: multipart/alternative; boundary=i\n\n--i\nContent-Type: text/plain\n\nx\n--i\nContent-Type: text/html\n\n<p>x</p>\n--i--\n--o\nContent-Type: image/jpeg; name=\"p.jpg\"\nContent-Disposition: attachment; filename=\"p.jpg\"\n\n/9j/\n--o--\n"), true},
		{"delivery report", msg("multipart/report; boundary=b", "--b\nContent-Type: text/plain\n\nfailed\n--b\nContent-Type: message/delivery-status\n\nStatus: 5.1.1\n--b--\n"), false},
		{"garbage", []byte("\x00\x01\x02"), false},
		{"empty", nil, false},
	}
	for _, c := range cases {
		if got := HasAttachment(c.raw); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
