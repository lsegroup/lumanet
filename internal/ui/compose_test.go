// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"testing"

	"lse.group/lumanet/internal/auth"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/mail/send"
)

func TestReplyReplyAllForwardPrefill(t *testing.T) {
	h := newHarness(t)
	h.login()
	find := func(q string) int64 {
		var l struct{ Messages []struct{ ID int64 } }
		h.get("/api/messages?q="+url.QueryEscape(q), &l)
		if len(l.Messages) == 0 {
			t.Fatalf("no message for %q", q)
		}
		return l.Messages[0].ID
	}
	type prefill struct {
		Account, To, Cc, Subject, Body, InReplyTo string
		References                                []string
	}
	get := func(id int64, mode string) prefill {
		var p prefill
		if code := h.get(fmt.Sprintf("/api/messages/%d/reply?mode=%s", id, mode), &p); code != 200 {
			t.Fatalf("%s: %d", mode, code)
		}
		return p
	}

	id := find(`subject:"supplier contract: signature"`)
	re := get(id, "reply")
	if re.Account != "store" || !strings.Contains(re.To, "alex@northwind.example") || re.Cc != "" ||
		re.Subject != "Re: Q4 supplier contract: signature needed" || !strings.Contains(re.Body, "wrote:\n> Hi,") ||
		!strings.HasPrefix(re.InReplyTo, "<demo-") || len(re.References) != 1 || re.References[0] != re.InReplyTo {
		t.Fatalf("reply: %+v", re)
	}
	if again := get(find(`subject:"Re: Q4"`), "reply"); strings.HasPrefix(again.Subject, "Re: Re:") {
		t.Fatalf("must not stack Re: prefixes: %q", again.Subject)
	}
	fw := get(id, "forward")
	if fw.Subject != "Fwd: Q4 supplier contract: signature needed" || !strings.Contains(fw.Body, "---------- Forwarded message ----------") ||
		!strings.Contains(fw.Body, "Hi,") || fw.InReplyTo != "" || fw.To != "" {
		t.Fatalf("forward: %+v", fw)
	}
	// reply-all must not put the user's own address on Cc
	all := get(find("Warehouse scanner"), "all")
	if strings.Contains(all.Cc, "store@lumanet.info") || !strings.Contains(all.To, "priya@contoso-demo.example") {
		t.Fatalf("reply all: %+v", all)
	}
	// HTML-only message is quoted as text
	html := get(find("Weekly"), "reply")
	if !strings.Contains(html.Body, "> Dev Weekly") || strings.Contains(html.Body, "<h2>") {
		t.Fatalf("html quoting: %q", html.Body)
	}
	if code := h.get(fmt.Sprintf("/api/messages/%d/reply?mode=nope", id), nil); code != 400 {
		t.Fatalf("bad mode: %d", code)
	}
}

type sentMail struct {
	srv   send.Server
	from  string
	rcpts []string
	raw   string
}

func TestSendEndpoint(t *testing.T) {
	p := newPlain(t)
	if code := p.call("/api/accounts", p.body("work", "secret", false), nil); code != 200 {
		t.Fatalf("setup: %d", code)
	}
	var got []sentMail
	var failWith error
	p.srv.ws.Deliver = func(_ context.Context, s send.Server, from string, rcpts []string, raw []byte) error {
		if failWith != nil {
			return failWith
		}
		got = append(got, sentMail{s, from, rcpts, string(raw)})
		return nil
	}
	body := func(m map[string]any) string {
		if _, ok := m["account"]; !ok {
			m["account"] = "work"
		}
		b, _ := json.Marshal(m)
		return string(b)
	}

	var out map[string]string
	code := p.call("/api/send", body(map[string]any{"to": "Bob <bob@example.net>", "cc": "carol@example.net", "bcc": "boss@example.net",
		"subject": "Hello", "body": "Hi Bob", "inReplyTo": "<orig@example.net>", "references": []string{"<root@example.net>"}}), &out)
	if code != 200 || out["messageId"] == "" {
		t.Fatalf("send: %d %v", code, out)
	}
	if len(got) != 1 {
		t.Fatalf("delivered %d messages", len(got))
	}
	m := got[0]
	if m.srv.Host != "127.0.0.1" || m.srv.Port != 465 || m.srv.Username != "me@example.com" || m.srv.Password != "secret" {
		t.Fatalf("server settings (host defaults to the mail server, port 465): %+v", m.srv)
	}
	if m.from != "me@example.com" || strings.Join(m.rcpts, ",") != "bob@example.net,carol@example.net,boss@example.net" {
		t.Fatalf("envelope: %s -> %v", m.from, m.rcpts)
	}
	if !strings.Contains(m.raw, `"Test User" <me@example.com>`) && !strings.Contains(m.raw, "Test User <me@example.com>") {
		t.Fatalf("the display name must be the sender name:\n%s", m.raw)
	}
	if !strings.Contains(strings.ToLower(m.raw), "in-reply-to: <orig@example.net>") || strings.Contains(m.raw, "boss@example.net") {
		t.Fatalf("raw:\n%s", m.raw)
	}
	pending, _ := p.srv.ws.Mail.PendingAppends("work")
	if len(pending) != 1 {
		t.Fatalf("a copy must be queued for the Sent folder, got %d", len(pending))
	}

	for what, bad := range map[string]map[string]any{
		"no recipient": {"subject": "x", "body": "y"},
		"bad address":  {"to": "not an address"},
		"unknown acct": {"to": "a@b.c", "account": "nobody"},
		"too many":     {"to": strings.Repeat("a@b.c, ", 101)},
	} {
		if c := p.call("/api/send", body(bad), nil); c < 400 {
			t.Errorf("%s: want an error, got %d", what, c)
		}
	}
	if len(got) != 1 {
		t.Fatal("invalid messages must not be delivered")
	}

	failWith = fmt.Errorf("%w: 535 5.7.8", auth.ErrRejected)
	if c := p.call("/api/send", body(map[string]any{"to": "bob@example.net"}), &out); c != 401 {
		t.Fatalf("rejected password: %d %v", c, out)
	}
	cfg, _ := config.Load()
	if !cfg.Find("work").AuthBlocked {
		t.Fatal("a rejected outgoing login must block the account")
	}
	failWith = nil
	if c := p.call("/api/send", body(map[string]any{"to": "bob@example.net"}), nil); c != 409 || len(got) != 1 {
		t.Fatalf("a blocked account must not send, got %d (delivered %d)", c, len(got))
	}
}

func TestSendRefusedInDemoMode(t *testing.T) {
	h := newHarness(t)
	h.login()
	if code := h.post("/api/send", `{"account":"store","to":"a@b.c"}`, lumanetHeader); code != 400 {
		t.Fatalf("demo mode must not send, got %d", code)
	}
}

func TestSafeFilename(t *testing.T) {
	cases := map[string]string{
		"report.pdf":                      "report.pdf",
		"../../etc/passwd":                "passwd",
		`C:\Users\x\evil.exe`:             "evil.exe",
		"a\"b\r\nX-Injected: 1.pdf":       "abX-Injected 1.pdf",
		"...":                             "attachment",
		"":                                "attachment",
		"Bericht Übersicht.pdf":           "Bericht Übersicht.pdf",
		strings.Repeat("x", 300) + ".pdf": strings.Repeat("x", 120),
	}
	for in, want := range cases {
		if got := SafeFilename(in); got != want {
			t.Errorf("SafeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAttachmentDownload(t *testing.T) {
	h := newHarness(t)
	h.login()
	var l struct{ Messages []struct{ ID int64 } }
	h.get("/api/messages?q="+url.QueryEscape("subject:agenda"), &l)
	id := l.Messages[0].ID

	var msg struct {
		Attachments []struct {
			Name string
			Type string
			Size int
		}
	}
	h.get(fmt.Sprintf("/api/messages/%d", id), &msg)
	if len(msg.Attachments) != 1 || msg.Attachments[0].Name != "board-agenda.pdf" || msg.Attachments[0].Size == 0 {
		t.Fatalf("attachment list: %+v", msg.Attachments)
	}

	resp, err := h.client.Get(h.ts.URL + fmt.Sprintf("/api/messages/%d/attachments/0", id))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.HasPrefix(data, []byte("%PDF-1.4")) || len(data) != msg.Attachments[0].Size {
		t.Fatalf("download: %d %d bytes", resp.StatusCode, len(data))
	}
	hdr := resp.Header
	if hdr.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(hdr.Get("Content-Disposition"), `attachment; filename="board-agenda.pdf"`) ||
		hdr.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(hdr.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("download must be a forced, neutral, sandboxed file: %v", hdr)
	}
	for path, want := range map[string]int{
		fmt.Sprintf("/api/messages/%d/attachments/9", id):  404,
		fmt.Sprintf("/api/messages/%d/attachments/-1", id): 400,
		fmt.Sprintf("/api/messages/%d/attachments/x", id):  400,
		"/api/messages/999999/attachments/0":               404,
	} {
		if code := h.get(path, nil); code != want {
			t.Errorf("%s: want %d, got %d", path, want, code)
		}
	}
}

func TestSendWithAttachments(t *testing.T) {
	p := newPlain(t)
	if code := p.call("/api/accounts", p.body("work", "secret", false), nil); code != 200 {
		t.Fatalf("setup: %d", code)
	}
	var raw []byte
	p.srv.ws.Deliver = func(_ context.Context, _ send.Server, _ string, _ []string, r []byte) error { raw = r; return nil }
	enc := func(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
	post := func(files []map[string]string) int {
		b, _ := json.Marshal(map[string]any{"account": "work", "to": "bob@example.net", "subject": "Files", "body": "see attached", "attachments": files})
		return p.call("/api/send", string(b), nil)
	}

	bin := []byte{0, 1, 2, 255, '\r', '\n', 'x'}
	if code := post([]map[string]string{{"name": "../../data.bin", "data": enc(bin)}, {"name": "note.txt", "data": enc([]byte("hello"))}}); code != 200 {
		t.Fatalf("send with files: %d", code)
	}
	got, err := RenderMessage(raw)
	if err != nil || len(got.Attachments) != 2 {
		t.Fatalf("sent attachments: %v %+v", err, got)
	}
	if got.Attachments[0].Name != "data.bin" || !bytes.Equal(got.Attachments[0].Data, bin) || got.Attachments[1].Name != "note.txt" || string(got.Attachments[1].Data) != "hello" {
		t.Fatalf("names must be cleaned and data intact: %+v", got.Attachments)
	}
	if !strings.Contains(got.Text, "see attached") {
		t.Fatalf("text part lost: %q", got.Text)
	}

	raw = nil
	big := bytes.Repeat([]byte("a"), 21<<20)
	if code := post([]map[string]string{{"name": "big.bin", "data": enc(big)}}); code != 413 || raw != nil {
		t.Fatalf("more than 20 MB must be refused, got %d", code)
	}
	if code := post([]map[string]string{{"name": "x", "data": "%%%not base64%%%"}}); code != 400 || raw != nil {
		t.Fatalf("bad data: %d", code)
	}
	many := make([]map[string]string, 21)
	for i := range many {
		many[i] = map[string]string{"name": "f", "data": enc([]byte("x"))}
	}
	if code := post(many); code != 400 || raw != nil {
		t.Fatalf("too many files: %d", code)
	}
}
