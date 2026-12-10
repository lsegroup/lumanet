// SPDX-License-Identifier: Apache-2.0

package send

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"

	gomail "github.com/emersion/go-message/mail"

	"lse.group/lumanet/internal/auth"
)

func TestBuild(t *testing.T) {
	m := Message{
		From:       mail.Address{Name: "Ana Müller", Address: "ana@example.org"},
		To:         []*mail.Address{{Name: "Bob", Address: "bob@example.net"}},
		Cc:         []*mail.Address{{Address: "carol@example.net"}},
		Bcc:        []*mail.Address{{Address: "secret@example.net"}},
		Subject:    "Grüße\nBcc: injected@evil.example",
		Body:       "Schöne Grüße\n.\nFrom here on a line starting with a dot and From\n",
		InReplyTo:  "<orig-1@example.net>",
		References: []string{"<root@example.net>"},
	}
	raw, id, err := Build(m, time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.HasSuffix(id, "@example.org") {
		t.Fatalf("message id %q", id)
	}
	lower := strings.ToLower(text) // header names are case-insensitive
	for _, want := range []string{"message-id: <" + id + ">", "in-reply-to: <orig-1@example.net>", "references: <root@example.net> <orig-1@example.net>",
		"content-type: text/plain; charset=utf-8", "content-transfer-encoding: quoted-printable", "mime-version: 1.0"} {
		if !strings.Contains(lower, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "secret@example.net") {
		t.Error("Bcc recipients must not appear in the headers")
	}
	if strings.Contains(text, "\nBcc: injected") || strings.Contains(strings.SplitN(text, "\r\n\r\n", 2)[0], "injected@evil") && strings.Contains(text, "\r\nBcc:") {
		t.Errorf("header injection through the subject:\n%s", text)
	}
	if strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") {
		t.Error("only CRLF line endings are allowed")
	}
	parsed, err := mail.ReadMessage(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(parsed.Body)
	if !strings.Contains(string(body), "=C3=BC") {
		t.Errorf("UTF-8 body must be quoted-printable encoded, got %q", body)
	}
	if got := m.Recipients(); len(got) != 3 || got[2] != "secret@example.net" {
		t.Errorf("recipients: %v", got)
	}
	if _, _, err := Build(Message{From: m.From}, time.Now()); err == nil {
		t.Error("a message without recipients must be refused")
	}
}

type received struct {
	from  string
	rcpts []string
	data  string
}

func startSMTP(t *testing.T, user, pass string) (Server, chan received) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	out := make(chan received, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				say := func(s string) { conn.Write([]byte(s + "\r\n")) }
				say("220 test ESMTP")
				var rc received
				authed := false
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					line = strings.TrimRight(line, "\r\n")
					up := strings.ToUpper(line)
					switch {
					case strings.HasPrefix(up, "EHLO"):
						say("250-test")
						say("250 AUTH PLAIN")
					case strings.HasPrefix(up, "AUTH PLAIN"):
						b, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(line[len("AUTH PLAIN"):]))
						if string(b) == "\x00"+user+"\x00"+pass {
							authed = true
							say("235 2.7.0 ok")
						} else {
							say("535 5.7.8 Authentication failed")
						}
					case strings.HasPrefix(up, "MAIL FROM:") && authed:
						rc.from = strings.Trim(line[len("MAIL FROM:"):], "<> ")
						say("250 ok")
					case strings.HasPrefix(up, "RCPT TO:") && authed:
						addr := strings.Trim(line[len("RCPT TO:"):], "<> ")
						if strings.HasPrefix(addr, "bad@") {
							say("550 5.1.1 no such user")
						} else {
							rc.rcpts = append(rc.rcpts, addr)
							say("250 ok")
						}
					case up == "DATA" && authed:
						say("354 go ahead")
						var sb strings.Builder
						for {
							l, err := r.ReadString('\n')
							if err != nil || l == ".\r\n" {
								break
							}
							sb.WriteString(strings.TrimPrefix(l, "."))
						}
						rc.data = sb.String()
						out <- rc
						say("250 2.0.0 queued")
					case up == "QUIT":
						say("221 bye")
						return
					default:
						say("503 bad sequence")
					}
				}
			}()
		}
	}()
	pool := x509.NewCertPool()
	pool.AddCert(mustParse(t, der))
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := net.LookupPort("tcp", port)
	return Server{Host: host, Port: p, Username: user, Password: pass, TLS: &tls.Config{RootCAs: pool, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS13}}, out
}

func mustParse(t *testing.T, der []byte) *x509.Certificate {
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDeliver(t *testing.T) {
	srv, inbox := startSMTP(t, "ana@example.org", "s3cret")
	raw, _, _ := Build(Message{From: mail.Address{Address: "ana@example.org"}, To: []*mail.Address{{Address: "bob@example.net"}},
		Bcc: []*mail.Address{{Address: "hidden@example.net"}}, Subject: "Hi", Body: "line one\n.\nline three"}, time.Now())
	if err := Deliver(context.Background(), srv, "ana@example.org", []string{"bob@example.net", "hidden@example.net"}, raw); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-inbox:
		if got.from != "ana@example.org" || strings.Join(got.rcpts, ",") != "bob@example.net,hidden@example.net" {
			t.Fatalf("envelope: %+v", got)
		}
		if !strings.Contains(got.data, "Subject: Hi") || !strings.Contains(got.data, "line three") || strings.Contains(got.data, "hidden@example.net") {
			t.Fatalf("data:\n%s", got.data)
		}
		body := got.data[strings.Index(got.data, "\r\n\r\n")+4:]
		if !strings.Contains(body, "\r\n.\r\n") {
			t.Fatalf("a lone dot line in the body must survive dot-stuffing, got %q", body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("nothing received")
	}
}

func TestDeliverWrongPasswordIsAuthRejected(t *testing.T) {
	srv, inbox := startSMTP(t, "ana@example.org", "s3cret")
	srv.Password = "wrong"
	err := Deliver(context.Background(), srv, "ana@example.org", []string{"bob@example.net"}, []byte("Subject: x\r\n\r\nx\r\n"))
	if !errors.Is(err, auth.ErrRejected) {
		t.Fatalf("want auth.ErrRejected, got %v", err)
	}
	if len(inbox) != 0 {
		t.Fatal("nothing may be delivered")
	}
}

func TestDeliverRefusedRecipientIsNotAnAuthError(t *testing.T) {
	srv, _ := startSMTP(t, "ana@example.org", "s3cret")
	err := Deliver(context.Background(), srv, "ana@example.org", []string{"bad@example.net"}, []byte("Subject: x\r\n\r\nx\r\n"))
	if err == nil || errors.Is(err, auth.ErrRejected) || !strings.Contains(err.Error(), "bad@example.net") {
		t.Fatalf("got %v", err)
	}
}

func TestBuildWithAttachments(t *testing.T) {
	bin := []byte{0, 1, 2, '\r', '\n', 255, 254, '\n', '.', '\n', 'F', 'r', 'o', 'm', ' '}
	raw, _, err := Build(Message{
		From: mail.Address{Address: "ana@example.org"}, To: []*mail.Address{{Address: "bob@example.net"}},
		Subject: "With files", Body: "See attached.\nSchöne Grüße",
		Attachments: []Attachment{{Name: "Bericht Übersicht.pdf", Data: bin}, {Name: "../../evil.sh\r\nX-Injected: 1", Data: []byte("x")}},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	mr, err := gomail.CreateReader(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var text string
	type file struct {
		name, ctype string
		data        []byte
	}
	var files []file
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p.Body)
		switch h := p.Header.(type) {
		case *gomail.InlineHeader:
			text = string(b)
		case *gomail.AttachmentHeader:
			name, _ := h.Filename()
			ct, _, _ := h.ContentType()
			files = append(files, file{name, ct, b})
		}
	}
	if !strings.Contains(text, "Schöne Grüße") {
		t.Fatalf("text part: %q", text)
	}
	if len(files) != 2 || files[0].name != "Bericht Übersicht.pdf" || files[0].ctype != "application/pdf" || string(files[0].data) != string(bin) {
		t.Fatalf("attachment 1 must round-trip byte for byte: %+v", files)
	}
	if files[1].ctype != "application/x-sh" && files[1].ctype != "application/octet-stream" && !strings.HasPrefix(files[1].ctype, "text/") {
		t.Fatalf("type must come from the extension: %q", files[1].ctype)
	}
	if strings.Contains(string(raw), "\r\nX-Injected") {
		t.Fatal("a file name must not inject headers")
	}
}

func TestBuildHTMLAlternative(t *testing.T) {
	for _, withFile := range []bool{false, true} {
		m := Message{
			From: mail.Address{Address: "ana@example.org"}, To: []*mail.Address{{Address: "bob@example.net"}},
			Subject: "Rich", Body: "Hello bold\nSchöne Grüße", HTML: "<div>Hello <b>bold</b><br>Schöne Grüße</div>",
		}
		if withFile {
			m.Attachments = []Attachment{{Name: "a.txt", Data: []byte("x")}}
		}
		raw, _, err := Build(m, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		mr, err := gomail.CreateReader(strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		var types []string
		var htmlPart, textPart string
		files := 0
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(p.Body)
			switch h := p.Header.(type) {
			case *gomail.InlineHeader:
				ct, _, _ := h.ContentType()
				types = append(types, ct)
				if ct == "text/html" {
					htmlPart = string(b)
				} else {
					textPart = string(b)
				}
			case *gomail.AttachmentHeader:
				files++
			}
		}
		if strings.Join(types, ",") != "text/plain,text/html" {
			t.Errorf("withFile=%v: parts %v", withFile, types)
		}
		if !strings.Contains(htmlPart, "<b>bold</b>") || !strings.Contains(htmlPart, "Schöne Grüße") || !strings.Contains(textPart, "Hello bold") {
			t.Errorf("withFile=%v: html %q text %q", withFile, htmlPart, textPart)
		}
		if files != btoi(withFile) {
			t.Errorf("withFile=%v: %d attachments", withFile, files)
		}
		if !withFile && !strings.Contains(string(raw), "multipart/alternative") {
			t.Errorf("top level is not multipart/alternative:\n%s", raw)
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestBuildRedirect(t *testing.T) {
	orig := "Received: from mx\r\nFrom: Carol <carol@example.net>\r\nTo: ana@example.org\r\nSubject: Hello\r\n\r\nBody\r\n"
	out, id, err := BuildRedirect([]byte(orig), mail.Address{Name: "Ana", Address: "ana@example.org"},
		[]*mail.Address{{Name: "Bob", Address: "bob@example.com"}}, time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"Resent-Date: Tue, 08 Dec 2026 11:00:00 +0000\r\n", "Resent-From: \"Ana\" <ana@example.org>\r\n", "Resent-To: \"Bob\" <bob@example.com>\r\n", "Resent-Message-ID: <" + id + ">\r\n"} {
		if !strings.HasPrefix(s, "Resent-") || !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if !strings.HasSuffix(s, orig) {
		t.Error("the original message must follow unchanged")
	}
	if _, _, err := BuildRedirect([]byte(orig), mail.Address{Address: "ana@example.org"}, nil, time.Now()); err == nil {
		t.Error("no recipients must fail")
	}
}

func TestBuildDraftWithoutRecipientsAndInlineImage(t *testing.T) {
	if _, _, err := Build(Message{From: mail.Address{Address: "ana@example.org"}, Subject: "x", Body: "y"}, time.Now()); err == nil {
		t.Fatal("a message without recipients must fail")
	}
	raw, _, err := Build(Message{
		Draft: true, From: mail.Address{Address: "ana@example.org"}, Subject: "Draft", Body: "Hello", HTML: `<div>Hello <img src="cid:logo.png@lumanet"></div>`,
		Inline: []Inline{{CID: "logo.png@lumanet", Name: "logo.png", Data: []byte{137, 80, 78, 71, 13, 10, 26, 10}}},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{"Content-Id: <logo.png@lumanet>", "Content-Disposition: inline", "text/html", "text/plain", "image/png"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if strings.Contains(s, "\r\nTo:") {
		t.Error("a draft without recipients has no To header")
	}
}

func TestBuildCalendarReplyPart(t *testing.T) {
	ics := "BEGIN:VCALENDAR\r\nMETHOD:REPLY\r\nVERSION:2.0\r\nPRODID:x\r\nEND:VCALENDAR\r\n"
	raw, _, err := Build(Message{From: mail.Address{Address: "ana@example.org"}, To: []*mail.Address{{Address: "bob@example.net"}},
		Subject: "Accepted: Review", Body: "Ana accepted.", ICal: ics}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{"multipart/alternative", "text/plain", "text/calendar; method=REPLY", "METHOD:REPLY"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if strings.Index(s, "text/plain") > strings.Index(s, "text/calendar") {
		t.Error("the plain text part must come first")
	}
}
