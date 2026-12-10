// SPDX-License-Identifier: Apache-2.0

// Package send builds outgoing messages and delivers them over SMTP with
// implicit TLS (port 465).
package send

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"

	"lse.group/lumanet/internal/auth"
)

// Attachment is a file sent with the message.
type Attachment struct {
	Name string
	Data []byte
}

// contentType picks the type from the file name only; the sender's claim is never trusted.
func contentType(name string) string {
	if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); t != "" {
		if mt, _, err := mime.ParseMediaType(t); err == nil {
			return mt
		}
	}
	return "application/octet-stream"
}

// Inline is an image shown inside the HTML part, referenced as cid:<CID>.
type Inline struct {
	CID  string
	Name string
	Data []byte
}

type Message struct {
	Draft       bool // a draft may have no recipients yet
	Inline      []Inline
	Attachments []Attachment
	From        mail.Address
	To, Cc      []*mail.Address
	Bcc         []*mail.Address
	Subject     string
	Body        string // plain text
	HTML        string // optional; when set the message is multipart/alternative
	ICal        string // optional answer to an invitation (iCalendar, METHOD:REPLY), sent as a text/calendar alternative
	InReplyTo   string
	References  []string
}

// Recipients returns every envelope recipient (To, Cc and Bcc).
func (m Message) Recipients() []string {
	var out []string
	for _, list := range [][]*mail.Address{m.To, m.Cc, m.Bcc} {
		for _, a := range list {
			out = append(out, a.Address)
		}
	}
	return out
}

func domainOf(addr string) string {
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		return addr[i+1:]
	}
	return "localhost"
}

func oneLine(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

func msgID(s string) string { return strings.Trim(strings.TrimSpace(s), "<>") }

func crlf(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

// altPart is one version of the same content; the richest one goes last.
type altPart struct{ ctype, data string }

// alternatives lists the versions of the body: plain text first, then the HTML or the calendar answer.
func (m Message) alternatives(text string) []altPart {
	switch {
	case m.HTML != "":
		return []altPart{{"text/plain; charset=utf-8", text}, {"text/html; charset=utf-8", crlf(m.HTML)}}
	case m.ICal != "":
		return []altPart{{"text/plain; charset=utf-8", text}, {"text/calendar; method=REPLY; charset=utf-8", crlf(m.ICal)}}
	}
	return nil
}

// writeAlternative writes the parts in order, as mail clients expect, then closes iw.
func writeAlternative(iw *gomail.InlineWriter, parts []altPart) error {
	for _, part := range parts {
		var ih gomail.InlineHeader
		ih.Set("Content-Type", part.ctype)
		ih.Set("Content-Transfer-Encoding", "quoted-printable")
		w, err := iw.CreatePart(ih)
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(part.data)); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
	}
	return iw.Close()
}

// Build renders the message as RFC 5322 text with CRLF line endings. Bcc
// recipients are not written to the headers.
func Build(m Message, now time.Time) (raw []byte, messageID string, err error) {
	if len(m.To)+len(m.Cc)+len(m.Bcc) == 0 && !m.Draft {
		return nil, "", errors.New("add at least one recipient")
	}
	var h gomail.Header
	h.SetDate(now)
	from := m.From
	h.SetAddressList("From", []*mail.Address{&from})
	if len(m.To) > 0 {
		h.SetAddressList("To", m.To)
	}
	if len(m.Cc) > 0 {
		h.SetAddressList("Cc", m.Cc)
	}
	h.SetSubject(oneLine(m.Subject))
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return nil, "", err
	}
	messageID = hex.EncodeToString(b) + "@" + domainOf(from.Address)
	h.SetMessageID(messageID)
	if id := msgID(m.InReplyTo); id != "" {
		h.SetMsgIDList("In-Reply-To", []string{id})
		var refs []string
		for _, r := range m.References {
			if r = msgID(r); r != "" {
				refs = append(refs, r)
			}
		}
		if len(refs) == 0 || refs[len(refs)-1] != id {
			refs = append(refs, id)
		}
		h.SetMsgIDList("References", refs)
	}
	h.Set("MIME-Version", "1.0")

	body := crlf(m.Body)
	alt := m.alternatives(body)
	var buf bytes.Buffer

	plain := len(m.Attachments) == 0 && len(m.Inline) == 0

	if plain && len(alt) > 0 {
		iw, err := gomail.CreateInlineWriter(&buf, h)
		if err != nil {
			return nil, "", err
		}
		if err := writeAlternative(iw, alt); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), messageID, nil
	}

	if plain {
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Content-Transfer-Encoding", "quoted-printable")
		w, err := message.CreateWriter(&buf, h.Header)
		if err != nil {
			return nil, "", err
		}
		if _, err := w.Write([]byte(body)); err != nil {
			return nil, "", err
		}
		if err := w.Close(); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), messageID, nil
	}

	mw, err := gomail.CreateWriter(&buf, h)
	if err != nil {
		return nil, "", err
	}
	if len(alt) > 0 {
		iw, err := mw.CreateInline()
		if err != nil {
			return nil, "", err
		}
		if err := writeAlternative(iw, alt); err != nil {
			return nil, "", err
		}
	} else {
		var ih gomail.InlineHeader
		ih.Set("Content-Type", "text/plain; charset=utf-8")
		ih.Set("Content-Transfer-Encoding", "quoted-printable")
		tw, err := mw.CreateSingleInline(ih)
		if err != nil {
			return nil, "", err
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			return nil, "", err
		}
		if err := tw.Close(); err != nil {
			return nil, "", err
		}
	}
	for _, im := range m.Inline {
		var ih gomail.AttachmentHeader
		ih.Set("Content-Type", contentType(im.Name))
		ih.Set("Content-Transfer-Encoding", "base64")
		ih.Set("Content-Disposition", `inline; filename="`+strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(im.Name)+`"`)
		ih.Set("Content-Id", "<"+im.CID+">")
		iw, err := mw.CreateAttachment(ih)
		if err != nil {
			return nil, "", err
		}
		if _, err := iw.Write(im.Data); err != nil {
			return nil, "", err
		}
		if err := iw.Close(); err != nil {
			return nil, "", err
		}
	}
	for _, a := range m.Attachments {
		var ah gomail.AttachmentHeader
		ah.Set("Content-Type", contentType(a.Name))
		ah.Set("Content-Transfer-Encoding", "base64")
		ah.SetFilename(a.Name)
		aw, err := mw.CreateAttachment(ah)
		if err != nil {
			return nil, "", err
		}
		if _, err := aw.Write(a.Data); err != nil {
			return nil, "", err
		}
		if err := aw.Close(); err != nil {
			return nil, "", err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), messageID, nil
}

// BuildRedirect returns raw with a Resent-* header block in front (RFC 5322
// section 3.6.6): the original message goes to the new recipients unchanged,
// and it is marked as resent by from.
func BuildRedirect(raw []byte, from mail.Address, to []*mail.Address, now time.Time) (out []byte, messageID string, err error) {
	if len(to) == 0 {
		return nil, "", errors.New("add at least one recipient")
	}
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return nil, "", err
	}
	messageID = hex.EncodeToString(b) + "@" + domainOf(from.Address)
	var rcpt []string
	for _, a := range to {
		rcpt = append(rcpt, a.String())
	}
	var buf bytes.Buffer
	buf.WriteString("Resent-Date: " + now.Format(time.RFC1123Z) + "\r\n")
	buf.WriteString("Resent-From: " + oneLine(from.String()) + "\r\n")
	buf.WriteString("Resent-To: " + oneLine(strings.Join(rcpt, ", ")) + "\r\n")
	buf.WriteString("Resent-Message-ID: <" + messageID + ">\r\n")
	buf.Write(raw)
	return buf.Bytes(), messageID, nil
}

type Server struct {
	Host     string
	Port     int
	Username string
	Password string
	// TLS overrides the default client configuration (tests).
	TLS *tls.Config
}

// Deliver sends raw to the recipients. A refused password is returned as
// auth.ErrRejected, after which the caller must not try again.
func Deliver(ctx context.Context, s Server, from string, rcpts []string, raw []byte) error {
	cfg := s.TLS
	if cfg == nil {
		cfg = &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	}
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: 20 * time.Second}, Config: cfg}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
	if err != nil {
		return fmt.Errorf("connect to %s: %w", s.Host, err)
	}
	conn.SetDeadline(time.Now().Add(90 * time.Second))
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()

	if err := c.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
		var te *textproto.Error
		if errors.As(err, &te) && (te.Code == 535 || te.Code == 534) {
			return fmt.Errorf("%w: %v", auth.ErrRejected, err)
		}
		return fmt.Errorf("log in to the outgoing server: %w", err)
	}
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("sender refused: %w", err)
	}
	for _, r := range rcpts {
		if err := c.Rcpt(r); err != nil {
			return fmt.Errorf("recipient %s refused: %w", r, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(raw); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("message refused: %w", err)
	}
	return c.Quit()
}
