// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/mail"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"lse.group/lumanet/branding"
	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/mail/send"
)

type sendInput struct {
	Account     string           `json:"account"`
	To          string           `json:"to"`
	Cc          string           `json:"cc"`
	Bcc         string           `json:"bcc"`
	Subject     string           `json:"subject"`
	Body        string           `json:"body"`
	HTML        string           `json:"html"`
	InReplyTo   string           `json:"inReplyTo"`
	References  []string         `json:"references"`
	Attachments []sendAttachment `json:"attachments"`
	Inline      []sendInline     `json:"inline"`
}

// sendInline is a picture written into the message; the HTML refers to it as cid:<CID>.
type sendInline struct {
	CID  string `json:"cid"`
	Name string `json:"name"`
	Data string `json:"data"` // base64
}

type sendAttachment struct {
	Name string `json:"name"`
	Data string `json:"data"` // base64
}

const (
	maxAttachments     = 20
	maxAttachmentTotal = 20 << 20 // most servers refuse more than 20-25 MB per message
)

// decodeAttachments checks and decodes the files of a message; on failure it has already answered.
func decodeAttachments(w http.ResponseWriter, in []sendAttachment) ([]send.Attachment, bool) {
	if len(in) > maxAttachments {
		fail(w, 400, fmt.Sprintf("At most %d attachments.", maxAttachments))
		return nil, false
	}
	var files []send.Attachment
	total := 0
	for _, a := range in {
		data, err := base64.StdEncoding.DecodeString(a.Data)
		if err != nil {
			fail(w, 400, "An attachment could not be read.")
			return nil, false
		}
		if total += len(data); total > maxAttachmentTotal {
			fail(w, 413, "The attachments are larger than 20 MB in total. Most mail servers refuse that; send fewer or smaller files.")
			return nil, false
		}
		files = append(files, send.Attachment{Name: SafeFilename(a.Name), Data: data})
	}
	return files, true
}

var inlineCIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}@lumanet$`)

const maxInlineImage = 10 << 20

// decodeInline checks and decodes the pictures of a message. Together with the
// attachments (used bytes) they stay within the same limit; on failure it has already answered.
func decodeInline(w http.ResponseWriter, in []sendInline, files []send.Attachment) ([]send.Inline, bool) {
	if len(in) > maxAttachments {
		fail(w, 400, "Too many pictures in the message.")
		return nil, false
	}
	total := 0
	for _, f := range files {
		total += len(f.Data)
	}
	var out []send.Inline
	for _, im := range in {
		name := SafeFilename(im.Name)
		switch strings.ToLower(filepath.Ext(name)) {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		default:
			fail(w, 400, "A picture in the message is not a PNG, JPEG, GIF or WebP file.")
			return nil, false
		}
		data, err := base64.StdEncoding.DecodeString(im.Data)
		if err != nil || !inlineCIDRe.MatchString(im.CID) {
			fail(w, 400, "A picture in the message could not be read.")
			return nil, false
		}
		if len(data) > maxInlineImage {
			fail(w, 413, "A picture in the message is larger than 10 MB.")
			return nil, false
		}
		if total += len(data); total > maxAttachmentTotal {
			fail(w, 413, "The pictures and attachments are larger than 20 MB in total. Most mail servers refuse that.")
			return nil, false
		}
		out = append(out, send.Inline{CID: im.CID, Name: name, Data: data})
	}
	return out, true
}

// brandSrcRe finds the company logo in a message: the editor shows it from the
// local server (/brand/...), but a recipient needs it inside the message.
var brandSrcRe = regexp.MustCompile(`src="/brand/(lse-logo-\d+\.png)"`)

// embedBrandImages replaces those local logo links with cid: references and
// returns the images to attach. Only files that are built into lumanet qualify.
func embedBrandImages(html string) (string, []send.Inline) {
	var inline []send.Inline
	seen := map[string]bool{}
	out := brandSrcRe.ReplaceAllStringFunc(html, func(m string) string {
		name := brandSrcRe.FindStringSubmatch(m)[1]
		data, err := branding.FS.ReadFile(name)
		if err != nil {
			return m
		}
		if !seen[name] {
			seen[name] = true
			inline = append(inline, send.Inline{CID: name + "@lumanet", Name: name, Data: data})
		}
		return `src="cid:` + name + `@lumanet"`
	})
	return out, inline
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	if s.demo {
		fail(w, 400, "Demo mode: nothing is sent.")
		return
	}
	var in sendInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&in); err != nil {
		fail(w, 400, "Bad request.")
		return
	}
	files, ok := decodeAttachments(w, in.Attachments)
	if !ok {
		return
	}
	pictures, ok := decodeInline(w, in.Inline, files)
	if !ok {
		return
	}
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	acct := cfg.Find(in.Account)
	switch {
	case acct == nil:
		fail(w, 404, "No such account.")
		return
	case acct.AuthBlocked:
		fail(w, 409, "This account is blocked after a failed login. Fix its password under Tools > Accounts.")
		return
	}
	if !s.sendMu.TryLock() {
		fail(w, 409, "A message is already being sent.")
		return
	}
	defer s.sendMu.Unlock()

	html, brand := embedBrandImages(in.HTML)
	inline := append(pictures, brand...)
	id, err := s.ws.SendMail(r.Context(), *acct, app.Outgoing{
		Account: in.Account, To: in.To, Cc: in.Cc, Bcc: in.Bcc, Subject: in.Subject, Body: in.Body, HTML: html, Inline: inline,
		InReplyTo: in.InReplyTo, References: in.References, Attachments: files,
	})
	switch {
	case app.IsAuthError(err):
		app.BlockAccount(cfg, acct.Name)
		fail(w, 401, "The outgoing server rejected the password. The account is now blocked so it does not get locked; fix the password under Tools > Accounts.")
		return
	case err != nil && id == "":
		fail(w, 502, err.Error())
		return
	}
	// The message is out: fetch the Sent copy in the background.
	s.startJob("sync", func(logf func(string, ...any)) {
		s.ws.SyncAccounts(context.Background(), cfg, acct.Name, app.What{Mail: true}, logf)
	})
	resp := map[string]string{"messageId": id}
	if err != nil {
		resp["warning"] = err.Error()
	}
	writeJSON(w, 200, resp)
}

func addrString(list []*mail.Address) string {
	parts := make([]string, len(list))
	for i, a := range list {
		parts[i] = a.String()
	}
	return strings.Join(parts, ", ")
}

func parseAddrs(s string) []*mail.Address {
	list, err := mail.ParseAddressList(s)
	if err != nil {
		return nil
	}
	return list
}

func prefixed(prefix, subject string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(subject)), strings.ToLower(prefix)) {
		return subject
	}
	return prefix + " " + subject
}

func quoteText(text string) string {
	lines := strings.Split(strings.ReplaceAll(strings.TrimRight(text, "\r\n"), "\r\n", "\n"), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, ">") {
			lines[i] = ">" + l
		} else {
			lines[i] = "> " + l
		}
	}
	return strings.Join(lines, "\n")
}

// handleReply prefills a reply, reply-all or forward for the composer.
func (s *Server) handleReply(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, 400, "bad id")
		return
	}
	mode := r.URL.Query().Get("mode")
	if mode != "reply" && mode != "all" && mode != "forward" {
		fail(w, 400, "mode must be reply, all or forward")
		return
	}
	m, err := s.ws.Mail.Get(id)
	if err != nil {
		fail(w, 404, "no such message")
		return
	}
	raw, err := s.ws.ReadMessage(id)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	b, err := RenderMessage(raw)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	text := b.Text
	if strings.TrimSpace(text) == "" {
		text = HTMLToText(b.HTML)
	}
	when := b.Date
	if t, err := time.Parse(time.RFC3339, b.Date); err == nil {
		when = t.Local().Format("Mon, 2 Jan 2006 15:04")
	}

	out := map[string]any{"account": m.Account, "to": "", "cc": "", "inReplyTo": "", "references": []string{}, "mode": mode, "quoteText": text, "quoteHtml": b.HTML}
	if mode == "forward" {
		out["attribution"] = "---------- Forwarded message ----------\nFrom: " + b.From + "\nDate: " + when + "\nSubject: " + b.Subject + "\nTo: " + b.To
		out["subject"] = prefixed("Fwd:", b.Subject)
		out["body"] = "\n\n---------- Forwarded message ----------\nFrom: " + b.From + "\nDate: " + when +
			"\nSubject: " + b.Subject + "\nTo: " + b.To + "\n\n" + text
		writeJSON(w, 200, out)
		return
	}

	cfg, _ := config.Load()
	own := map[string]bool{}
	for _, a := range cfg.Accounts {
		own[strings.ToLower(a.Email)] = true
	}
	primary := parseAddrs(firstNonEmpty(b.ReplyTo, b.From))
	seen := map[string]bool{}
	var to, cc []*mail.Address
	for _, a := range primary {
		seen[strings.ToLower(a.Address)] = true
		to = append(to, a)
	}
	if mode == "all" {
		for _, a := range append(parseAddrs(b.To), parseAddrs(b.Cc)...) {
			k := strings.ToLower(a.Address)
			if own[k] || seen[k] {
				continue
			}
			seen[k] = true
			cc = append(cc, a)
		}
	}
	var refs []string
	for _, f := range strings.Fields(b.References) {
		refs = append(refs, f)
	}
	if b.MessageID != "" {
		refs = append(refs, b.MessageID)
	}
	out["to"], out["cc"] = addrString(to), addrString(cc)
	out["subject"] = prefixed("Re:", b.Subject)
	out["inReplyTo"], out["references"] = b.MessageID, refs
	out["attribution"] = "On " + when + ", " + b.From + " wrote:"
	out["body"] = "\n\nOn " + when + ", " + b.From + " wrote:\n" + quoteText(text) + "\n"
	writeJSON(w, 200, out)
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// handleRedirect sends a received message on to other people (Resent-* headers).
func (s *Server) handleRedirect(w http.ResponseWriter, r *http.Request) {
	if s.demo {
		fail(w, 400, "Demo mode: nothing is sent.")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, 400, "bad id")
		return
	}
	var in struct {
		To string `json:"to"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		fail(w, 400, "Bad request.")
		return
	}
	m, err := s.ws.Mail.Get(id)
	if err != nil {
		fail(w, 404, "no such message")
		return
	}
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	acct := cfg.Find(m.Account)
	switch {
	case acct == nil:
		fail(w, 404, "No such account.")
		return
	case acct.AuthBlocked:
		fail(w, 409, "This account is blocked after a failed login. Fix its password under Settings > Accounts.")
		return
	}
	raw, err := s.ws.ReadMessage(id)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if !s.sendMu.TryLock() {
		fail(w, 409, "A message is already being sent.")
		return
	}
	defer s.sendMu.Unlock()
	msgID, err := s.ws.RedirectMail(r.Context(), *acct, raw, in.To)
	switch {
	case app.IsAuthError(err):
		app.BlockAccount(cfg, acct.Name)
		fail(w, 401, "The outgoing server rejected the password. The account is now blocked so it does not get locked; fix the password under Settings > Accounts.")
		return
	case err != nil:
		fail(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"messageId": msgID})
}

// handleDraft saves the message being written to the server's Drafts folder.
func (s *Server) handleDraft(w http.ResponseWriter, r *http.Request) {
	if s.demo {
		fail(w, 400, "Demo mode: nothing is saved.")
		return
	}
	var in sendInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&in); err != nil {
		fail(w, 400, "Bad request.")
		return
	}
	files, ok := decodeAttachments(w, in.Attachments)
	if !ok {
		return
	}
	pictures, ok := decodeInline(w, in.Inline, files)
	if !ok {
		return
	}
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	acct := cfg.Find(in.Account)
	if acct == nil {
		fail(w, 404, "No such account.")
		return
	}
	html, brand := embedBrandImages(in.HTML)
	inline := append(pictures, brand...)
	id, err := s.ws.SaveDraft(*acct, app.Outgoing{
		Account: in.Account, To: in.To, Cc: in.Cc, Bcc: in.Bcc, Subject: in.Subject, Body: in.Body, HTML: html, Inline: inline,
		InReplyTo: in.InReplyTo, References: in.References, Attachments: files,
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	s.startJob("sync", func(logf func(string, ...any)) {
		s.ws.SyncAccounts(context.Background(), cfg, acct.Name, app.What{Mail: true}, logf)
	})
	writeJSON(w, 200, map[string]string{"messageId": id})
}
