// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // registers the legacy charsets (ISO-8859-x, Windows-125x, ...)
	"github.com/emersion/go-message/mail"

	"lse.group/lumanet/internal/calendar"
)

const (
	maxPartBytes       = 10 << 20
	maxAttachmentBytes = 256 << 20
	maxCIDBytes        = 1536 << 10
)

type Attachment struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
	Data []byte `json:"-"`
	// Invite is the index in Body.Invites when this file is a calendar event; lumanet handles those itself.
	Invite *int `json:"invite,omitempty"`
}

// isCalendarPart reports whether a part is an iCalendar file.
func isCalendarPart(ct, name string) bool {
	return ct == "text/calendar" || ct == "application/ics" || strings.HasSuffix(strings.ToLower(name), ".ics")
}

// addAttachment lists a file of the message. A calendar file is also read as an invitation; the same event
// arriving twice (inline and as a file, as several programs send it) is listed once.
func (b *Body) addAttachment(name, ct string, content []byte) {
	att := Attachment{Name: name, Type: ct, Size: int64(len(content)), Data: content}
	if isCalendarPart(ct, name) {
		if inv, err := calendar.ParseInvite(content); err == nil {
			for _, have := range b.Invites {
				if have.UID == inv.UID && have.Method == inv.Method && have.Sequence == inv.Sequence {
					return
				}
			}
			n := len(b.Invites)
			b.Invites = append(b.Invites, inv)
			att.Invite = &n
			if att.Name == ct {
				att.Name = "invitation.ics"
			}
		}
	}
	b.Attachments = append(b.Attachments, att)
}

// Body is a message prepared for display.
type Body struct {
	From          string            `json:"from"`
	To            string            `json:"to"`
	Cc            string            `json:"cc"`
	Subject       string            `json:"subject"`
	MessageID     string            `json:"messageId"`
	References    string            `json:"references"`
	ReplyTo       string            `json:"replyTo"`
	Date          string            `json:"date"`
	Text          string            `json:"text"`
	HTML          string            `json:"html"`
	Attachments   []Attachment      `json:"attachments"`
	RemoteContent bool              `json:"remoteContent"`
	Invites       []calendar.Invite `json:"invites"`
	ToList        []string          `json:"toList"`
	CcList        []string          `json:"ccList"`
	FromDomain    string            `json:"fromDomain"`
	RemoteDomains []string          `json:"remoteDomains"`
}

var tableRe = regexp.MustCompile(`(?i)<table[\s>]`)

var remoteRe = regexp.MustCompile(`(?i)(<img[^>]+src\s*=\s*["']?\s*https?://|url\(\s*["']?\s*https?://|<link[^>]+href\s*=\s*["']?\s*https?://)`)

// remoteHostRe captures the host of every remote image or stylesheet.
var remoteHostRe = regexp.MustCompile(`(?i)(?:<img[^>]+src\s*=\s*["']?\s*|url\(\s*["']?\s*|<link[^>]+href\s*=\s*["']?\s*)https?://([^/"'\s)>?#:]+)`)

func remoteDomains(html string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, m := range remoteHostRe.FindAllStringSubmatch(html, -1) {
		d := strings.ToLower(m[1])
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

func addressList(h mail.Header, key string) []string {
	list, err := h.AddressList(key)
	if err != nil || len(list) == 0 {
		if v := strings.TrimSpace(h.Get(key)); v != "" {
			return []string{v}
		}
		return []string{}
	}
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.String()
	}
	return out
}

func fromDomain(h mail.Header) string {
	list, err := h.AddressList("From")
	if err != nil || len(list) == 0 {
		return ""
	}
	a := list[0].Address
	return strings.ToLower(a[strings.LastIndex(a, "@")+1:])
}

func addresses(h mail.Header, key string) string {
	list, err := h.AddressList(key)
	if err != nil || len(list) == 0 {
		return h.Get(key)
	}
	parts := make([]string, len(list))
	for i, a := range list {
		parts[i] = a.String()
	}
	return strings.Join(parts, ", ")
}

// RenderMessage parses an RFC 822 message for display. HTML is returned
// without scripts removed: the UI shows it in a sandboxed frame with a
// restrictive Content-Security-Policy (see FrameDocument).
func RenderMessage(raw []byte) (*Body, error) {
	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if mr == nil || (err != nil && !message.IsUnknownCharset(err)) {
		return nil, fmt.Errorf("parse message: %w", err)
	}
	h := mr.Header
	b := &Body{
		From:        addresses(h, "From"),
		To:          addresses(h, "To"),
		Cc:          addresses(h, "Cc"),
		ToList:      addressList(h, "To"),
		CcList:      addressList(h, "Cc"),
		FromDomain:  fromDomain(h),
		ReplyTo:     addresses(h, "Reply-To"),
		MessageID:   strings.TrimSpace(h.Get("Message-Id")),
		References:  strings.TrimSpace(h.Get("References")),
		Attachments: []Attachment{},
		Invites:     []calendar.Invite{},
	}
	if subj, err := h.Subject(); err == nil {
		b.Subject = subj
	} else {
		b.Subject = h.Get("Subject")
	}
	if d, err := h.Date(); err == nil {
		b.Date = d.Format(time.RFC3339)
	}

	cids := map[string]string{}
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if p == nil {
			if err != nil {
				break
			}
			continue
		}
		switch ph := p.Header.(type) {
		case *mail.InlineHeader:
			ct, _, _ := ph.ContentType()
			content, _ := io.ReadAll(io.LimitReader(p.Body, maxPartBytes))
			switch {
			case ct == "text/plain" && b.Text == "":
				b.Text = string(content)
			case ct == "text/html" && b.HTML == "":
				b.HTML = string(content)
			case strings.HasPrefix(ct, "image/") && addCID(cids, ph.Get("Content-Id"), ct, content):
			default:
				b.addAttachment(partName(ph.Get("Content-Disposition"), ct), ct, content)
			}
		case *mail.AttachmentHeader:
			ct, _, _ := ph.ContentType()
			name, _ := ph.Filename()
			content, _ := io.ReadAll(io.LimitReader(p.Body, maxAttachmentBytes))
			if strings.HasPrefix(ct, "image/") && addCID(cids, ph.Get("Content-Id"), ct, content) {
				continue // shown inside the HTML, not an attachment
			}
			if name == "" {
				name = partName("", ct)
			}
			b.addAttachment(name, ct, content)
		}
	}

	for id, uri := range cids {
		b.HTML = strings.ReplaceAll(b.HTML, "cid:"+id, uri)
	}
	b.RemoteContent = remoteRe.MatchString(b.HTML)
	b.RemoteDomains = remoteDomains(b.HTML)
	return b, nil
}

func addCID(m map[string]string, header, ct string, content []byte) bool {
	id := strings.Trim(strings.TrimSpace(header), "<>")
	if id == "" || len(content) == 0 || len(content) > maxCIDBytes {
		return false
	}
	m[id] = "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(content)
	return true
}

func partName(disposition, ct string) string {
	if ct == "" {
		return "attachment"
	}
	return ct
}

// FrameDocument wraps message HTML for a sandboxed, script-less iframe. The
// policy allows only embedded (data:) images and inline styles, so remote
// images (tracking pixels) are blocked.
func FrameDocument(html string) string { return FrameDocumentImages(html, "data:") }

// FrameDocumentImages is FrameDocument with a chosen img-src policy (see imageSources).
func FrameDocumentImages(html, imgSrc string) string {
	// A designed newsletter (tables) fills the frame itself; plain mail gets a margin so the text does not touch the edge.
	margin := "12px"
	if tableRe.MatchString(html) {
		margin = "0"
	}
	return `<!doctype html><html><head><meta charset="utf-8">` +
		`<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src ` + imgSrc + `; style-src 'unsafe-inline'; font-src data:">` +
		`<meta name="referrer" content="no-referrer"><base target="_blank">` +
		`<style>body{margin:` + margin + `;font:14px/1.45 system-ui,sans-serif;word-wrap:break-word}img{max-width:100%;height:auto}</style>` +
		`</head><body>` + html + `</body></html>`
}

var (
	dropBlocks = regexp.MustCompile(`(?is)<(script|style|head)[^>]*>.*?</(script|style|head)>`)
	breaks     = regexp.MustCompile(`(?i)<\s*(br|/p|/div|/tr|/li|/h[1-6])[^>]*>`)
	anyTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	manyBlank  = regexp.MustCompile(`\n{3,}`)
)

// HTMLToText is a plain-text rendering good enough for quoting in a reply.
func HTMLToText(s string) string {
	s = dropBlocks.ReplaceAllString(s, "")
	s = breaks.ReplaceAllString(s, "\n")
	s = anyTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return strings.TrimSpace(manyBlank.ReplaceAllString(s, "\n\n"))
}

// SafeFilename reduces a file name from outside to a harmless single path
// component: no directories, no control characters, no quotes, limited length.
func SafeFilename(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f || r == '"' || r == ':' || r == '*' || r == '?' || r == '<' || r == '>' || r == '|':
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(strings.Trim(b.String(), "."))
	if r := []rune(out); len(r) > 120 {
		out = string(r[:120])
	}
	if out == "" {
		return "attachment"
	}
	return out
}
