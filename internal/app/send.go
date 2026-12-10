// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/mail/send"
)

// Outgoing is a message the user wrote. To, Cc and Bcc are address lists as
// typed ("Ana <ana@x.org>, bob@y.org").
type Outgoing struct {
	Account     string
	To, Cc      string
	Bcc         string
	Subject     string
	Body        string
	HTML        string
	ICal        string // answer to an invitation: iCalendar with METHOD:REPLY
	InReplyTo   string
	References  []string
	Attachments []send.Attachment
	Inline      []send.Inline
}

const maxRecipients = 100

func parseList(label, s string) ([]*mail.Address, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	list, err := mail.ParseAddressList(s)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", label, err)
	}
	return list, nil
}

// SaveDraft stores the message as a draft: it is queued for the server's Drafts
// folder and nothing is sent. Recipients are optional.
func (w *Workspace) SaveDraft(a config.Account, o Outgoing) (string, error) {
	to, err := parseList("To", o.To)
	if err != nil {
		return "", err
	}
	cc, err := parseList("Cc", o.Cc)
	if err != nil {
		return "", err
	}
	bcc, err := parseList("Bcc", o.Bcc)
	if err != nil {
		return "", err
	}
	m := send.Message{
		Draft: true, From: mail.Address{Name: a.DisplayName, Address: a.Email}, To: to, Cc: cc, Bcc: bcc,
		Subject: o.Subject, Body: o.Body, HTML: o.HTML, ICal: o.ICal, Inline: o.Inline, InReplyTo: o.InReplyTo, References: o.References, Attachments: o.Attachments,
	}
	raw, id, err := send.Build(m, time.Now())
	if err != nil {
		return "", err
	}
	if err := w.Mail.QueueAppendKind(a.Name, "draft", raw); err != nil {
		return "", fmt.Errorf("The draft could not be saved: %w", err)
	}
	return id, nil
}

// RedirectMail sends an existing message on to new recipients, unchanged apart
// from the Resent-* headers. No copy is saved to Sent.
func (w *Workspace) RedirectMail(ctx context.Context, a config.Account, raw []byte, to string) (string, error) {
	list, err := parseList("To", to)
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", errors.New("Add at least one recipient.")
	}
	if len(list) > maxRecipients {
		return "", fmt.Errorf("At most %d recipients per message.", maxRecipients)
	}
	pw, err := config.Password(a.Name)
	if err != nil {
		return "", fmt.Errorf("No saved password for this account (%v).", err)
	}
	from := mail.Address{Name: a.DisplayName, Address: a.Email}
	out, id, err := send.BuildRedirect(raw, from, list, time.Now())
	if err != nil {
		return "", err
	}
	var rcpts []string
	for _, r := range list {
		rcpts = append(rcpts, r.Address)
	}
	host, port := a.SMTPAddr()
	srv := send.Server{Host: host, Port: port, Username: a.Username, Password: pw}
	if err := w.Deliver(ctx, srv, a.Email, rcpts, out); err != nil {
		return "", err
	}
	return id, nil
}

// SendMail delivers the message through the account's outgoing server and
// queues a copy for the server's Sent folder. A rejected password comes back
// as an auth error; the caller must block the account.
func (w *Workspace) SendMail(ctx context.Context, a config.Account, o Outgoing) (string, error) {
	to, err := parseList("To", o.To)
	if err != nil {
		return "", err
	}
	cc, err := parseList("Cc", o.Cc)
	if err != nil {
		return "", err
	}
	bcc, err := parseList("Bcc", o.Bcc)
	if err != nil {
		return "", err
	}
	if len(to)+len(cc)+len(bcc) == 0 {
		return "", errors.New("Add at least one recipient.")
	}
	if len(to)+len(cc)+len(bcc) > maxRecipients {
		return "", fmt.Errorf("At most %d recipients per message.", maxRecipients)
	}
	pw, err := config.Password(a.Name)
	if err != nil {
		return "", fmt.Errorf("No saved password for this account (%v).", err)
	}
	m := send.Message{
		From: mail.Address{Name: a.DisplayName, Address: a.Email}, To: to, Cc: cc, Bcc: bcc,
		Subject: o.Subject, Body: o.Body, HTML: o.HTML, ICal: o.ICal, Inline: o.Inline, InReplyTo: o.InReplyTo, References: o.References, Attachments: o.Attachments,
	}
	raw, id, err := send.Build(m, time.Now())
	if err != nil {
		return "", err
	}
	host, port := a.SMTPAddr()
	srv := send.Server{Host: host, Port: port, Username: a.Username, Password: pw}
	if err := w.Deliver(ctx, srv, a.Email, m.Recipients(), raw); err != nil {
		return "", err
	}
	if err := w.Mail.QueueAppend(a.Name, raw); err != nil {
		return id, fmt.Errorf("The message was sent, but its copy could not be queued for the Sent folder: %w", err)
	}
	return id, nil
}
