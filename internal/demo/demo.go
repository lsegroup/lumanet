// SPDX-License-Identifier: Apache-2.0

// Package demo fills an empty ~/.lumanet-style home with fictional mail,
// events and contacts, written as real mbox, .ics and .vcf files, so the
// interface can be tried without any account.
package demo

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/calendar"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/contacts"
	"lse.group/lumanet/internal/filestore"
	"lse.group/lumanet/internal/layout"
	"lse.group/lumanet/internal/mail/mbox"
	"lse.group/lumanet/internal/mail/rebuild"
)

type msg struct {
	folder, from, to, subject, body string
	daysAgo                         int
	flags                           string
	html                            string
}

const pixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

var messages = []msg{
	{"INBOX", "Alex Morgan <alex@northwind.example>", "store@lumanet.info", "Q4 supplier contract: signature needed", "Hi,\n\nthe revised contract is ready for your signature. Legal has approved clause 7.\n\nThanks,\nAlex", 0, "", ""},
	{"INBOX", "Northwind Billing <billing@mail.northwind.example>", "store@lumanet.info", "Invoice 2026-1187 is available", "Your invoice 2026-1187 for 1,240.00 USD is available.\nDue date: in 14 days.", 1, `\Seen`, ""},
	{"INBOX", "Priya Raman <priya@contoso-demo.example>", "store@lumanet.info", "Re: Warehouse scanner rollout", "Rollout is on track. We tested 40 devices today, two need firmware updates.\n\nPriya", 1, "", ""},
	{"INBOX", "Dev Weekly <news@devweekly.example>", "store@lumanet.info", "This week: Go 1.27 tips, SQLite FTS5 and more", "", 2, `\Seen`,
		`<h2>Dev Weekly</h2><p>Top stories this week.</p><p><img src="cid:logo1" width="24" height="24"> Embedded logo (shown)</p><p><img src="https://tracker.example/pixel.gif"> Remote image (blocked)</p><p><a href="https://example.org/go">Read the full issue</a></p>`},
	{"INBOX", "Sam Ortiz <sam@fabrikam-demo.example>", "store@lumanet.info", "Lunch on Thursday?", "Are you free Thursday at 12:30? I know a new place near the harbour.", 3, `\Seen \Flagged`, ""},
	{"INBOX", "Jonas Müller <jonas@example.de>", "store@lumanet.info", "Grüße aus München", "Schöne Grüße aus München! Die Unterlagen sind unterwegs.", 4, `\Seen`, ""},
	{"INBOX", "Northwind Support <support@northwind.example>", "store@lumanet.info", "Your ticket #48213 was updated", "A support engineer replied to your ticket. Open the ticket portal to read the answer.", 6, `\Seen`, ""},
	{"INBOX", "Alex Morgan <alex@northwind.example>", "store@lumanet.info", "Draft agenda for the board meeting", "Attached is the draft agenda. Please add anything missing before Friday.", 8, `\Seen`, ""},
	{"INBOX", "Priya Raman <priya@contoso-demo.example>", "admin@lumanet.info", "Server maintenance window", "We plan maintenance on Saturday 02:00-04:00 UTC. No action needed on your side.", 9, "", ""},
	{"Sent", "store@lumanet.info", "Alex Morgan <alex@northwind.example>", "Re: Q4 supplier contract: signature needed", "Thanks Alex, I will sign it tomorrow morning.", 0, `\Seen`, ""},
	{"Sent", "store@lumanet.info", "Sam Ortiz <sam@fabrikam-demo.example>", "Re: Lunch on Thursday?", "Thursday 12:30 works. See you there!", 2, `\Seen`, ""},
	{"Archive/2026", "Northwind Billing <billing@mail.northwind.example>", "store@lumanet.info", "Invoice 2026-1102 paid", "We received your payment. Thank you.", 40, `\Seen`, ""},
	{"Archive/2026", "Alex Morgan <alex@northwind.example>", "store@lumanet.info", "Kick-off notes", "Notes from the kick-off call are attached below.", 55, `\Seen`, ""},
	{"Junk", "Prize Desk <win@prizes.example>", "store@lumanet.info", "You have won a prize!!!", "Click here to claim your reward now.", 12, "", ""},
	{"Trash", "Dev Weekly <news@devweekly.example>", "store@lumanet.info", "Last week: old newsletter", "Nothing important here.", 20, `\Seen`, ""},
	{"INBOX", "Priya Raman <priya@contoso-demo.example>", "admin@lumanet.info", "Backup report: all green", "Nightly backups completed. 14 of 14 jobs succeeded.", 0, "", ""},
	{"INBOX", "Monitoring <alerts@monitor.example>", "admin@lumanet.info", "Disk usage 82% on atl-web-021", "Disk usage on atl-web-021 reached 82%. Threshold: 80%.", 1, "", ""},
}

// demoAttachments maps a subject to the name of a (generated) PDF attached to that message.
var demoAttachments = map[string]string{"Draft agenda for the board meeting": "board-agenda.pdf"}

var accountOf = map[string]string{"store@lumanet.info": "store", "admin@lumanet.info": "admin"}

func rfc822(m msg, id int, sent time.Time) string {
	var b strings.Builder
	enc := func(s string) string {
		for _, r := range s {
			if r > 127 {
				return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
			}
		}
		return s
	}
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <demo-%d@lumanet.example>\r\nMIME-Version: 1.0\r\n",
		m.from, m.to, enc(m.subject), sent.Format(time.RFC1123Z), id)
	if attach := demoAttachments[m.subject]; attach != "" {
		pdf := "%PDF-1.4\n% demo attachment generated by lumanet\n1 0 obj << /Type /Catalog >> endobj\ntrailer << /Root 1 0 R >>\n%%EOF\n"
		fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=mix\r\n\r\n--mix\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n"+
			"--mix\r\nContent-Type: application/pdf; name=\"%s\"\r\nContent-Disposition: attachment; filename=\"%s\"\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n--mix--\r\n",
			wrap(base64.StdEncoding.EncodeToString([]byte(m.body))), attach, attach, wrap(base64.StdEncoding.EncodeToString([]byte(pdf))))
		return b.String()
	}
	if m.html == "" {
		fmt.Fprintf(&b, "Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n",
			wrap(base64.StdEncoding.EncodeToString([]byte(m.body))))
		return b.String()
	}
	fmt.Fprintf(&b, "Content-Type: multipart/related; boundary=rel\r\n\r\n--rel\r\nContent-Type: text/html; charset=utf-8\r\n\r\n%s\r\n"+
		"--rel\r\nContent-Type: image/png\r\nContent-Id: <logo1>\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n--rel--\r\n", m.html, pixel)
	return b.String()
}

func wrap(s string) string {
	var out []string
	for len(s) > 76 {
		out, s = append(out, s[:76]), s[76:]
	}
	return strings.Join(append(out, s), "\r\n")
}

// Seed writes the demo home. The workspace must already be open on l.
func Seed(l layout.Layout, ws *app.Workspace) error {
	now := time.Now()
	cfg := &config.File{Accounts: []config.Account{
		{Name: "store", Email: "store@lumanet.info", Username: "store@lumanet.info", Host: "demo.invalid", Port: 993, DAVURL: "https://demo.invalid/radicale/"},
		{Name: "admin", Email: "admin@lumanet.info", Username: "admin@lumanet.info", Host: "demo.invalid", Port: 993},
	}}
	if err := cfg.Save(); err != nil {
		return err
	}

	uid := map[string]uint32{}
	for i, m := range messages {
		account := "store"
		for addr, name := range accountOf {
			if strings.Contains(m.to, addr) || m.from == addr {
				account = name
			}
		}
		if err := l.Ensure(account); err != nil {
			return err
		}
		key := account + "/" + m.folder
		uid[key]++
		sent := now.AddDate(0, 0, -m.daysAgo).Add(-time.Duration(i) * 37 * time.Minute)
		path := layout.MailboxPath(l.Email(account), m.folder, '/')
		_, err := mbox.Append(path, []mbox.Entry{{
			Message: []byte(rfc822(m, i, sent)), Received: sent,
			Headers: []mbox.Header{
				{Name: "X-Lumanet-Folder", Value: url.PathEscape(m.folder)},
				{Name: "X-Lumanet-UIDValidity", Value: "1"},
				{Name: "X-Lumanet-UID", Value: strconv.Itoa(int(uid[key]))},
				{Name: "X-Lumanet-Flags", Value: m.flags},
			},
		}})
		if err != nil {
			return err
		}
	}
	quiet := func(string, ...any) {}
	for _, a := range cfg.Accounts {
		if err := rebuild.Account(ws.Mail, a.Name, l.Email(a.Name), quiet); err != nil {
			return err
		}
	}

	if err := seedCalendar(l, ws, now, quiet); err != nil {
		return err
	}
	return seedContacts(l, ws, quiet)
}

func ics(uid, summary, location, dtstart, dtend, extra string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//LSE Group//lumanet demo//EN\r\nBEGIN:VEVENT\r\nUID:" + uid +
		"\r\nDTSTAMP:20260101T000000Z\r\n" + dtstart + "\r\n" + dtend + "\r\n" + extra + "SUMMARY:" + summary +
		"\r\nLOCATION:" + location + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
}

func seedCalendar(l layout.Layout, ws *app.Workspace, now time.Time, logf calendar.Logf) error {
	root := l.Calendar("store")
	day := func(offset int) time.Time {
		t := now.AddDate(0, 0, offset)
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
	utc := func(t time.Time, h, m int) string {
		return t.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Format("20060102T150405Z")
	}
	date := func(t time.Time) string { return t.Format("20060102") }

	work := map[string]string{
		"standup.ics":  ics("demo-standup", "Team standup", "Room 2", "DTSTART:"+utc(day(-14), 14, 30), "DTEND:"+utc(day(-14), 14, 45), "RRULE:FREQ=DAILY;BYDAY=MO,TU,WE,TH,FR\r\n"),
		"board.ics":    ics("demo-board", "Board meeting", "HQ, Conference room", "DTSTART:"+utc(day(2), 15, 0), "DTEND:"+utc(day(2), 17, 0), ""),
		"contract.ics": ics("demo-contract", "Supplier contract call", "Video call", "DTSTART:"+utc(day(1), 18, 0), "DTEND:"+utc(day(1), 18, 45), ""),
		"review.ics":   ics("demo-review", "Quarterly review", "", "DTSTART:"+utc(day(5), 13, 0), "DTEND:"+utc(day(5), 14, 30), ""),
	}
	personal := map[string]string{
		"lunch.ics":   ics("demo-lunch", "Lunch with Sam", "Harbour Bistro", "DTSTART:"+utc(day(3), 16, 30), "DTEND:"+utc(day(3), 17, 30), ""),
		"dentist.ics": ics("demo-dentist", "Dentist", "", "DTSTART;VALUE=DATE:"+date(day(4)), "DTEND;VALUE=DATE:"+date(day(5)), ""),
	}
	for _, set := range []struct {
		name, color string
		files       map[string]string
	}{{"Work", "#2a68de", work}, {"Personal", "#1a7f4b", personal}} {
		dir := filestore.DirName(set.name, "")
		if err := filestore.WriteMeta(root, dir, filestore.Meta{Href: "/store/" + strings.ToLower(set.name) + "/", Name: set.name, Color: set.color}); err != nil {
			return err
		}
		for f, content := range set.files {
			if _, err := filestore.WriteItem(root, dir, f, []byte(content)); err != nil {
				return err
			}
		}
	}
	return calendar.Rebuild(ws.Calendar, "store", root, logf)
}

func seedContacts(l layout.Layout, ws *app.Workspace, logf contacts.Logf) error {
	root := l.Addressbook("store")
	people := []struct{ name, org, title, email, phone, city string }{
		{"Alex Morgan", "Northwind Traders", "Head of Procurement", "alex@northwind.example", "+1 555 0101", "Seattle, WA"},
		{"Priya Raman", "Contoso Demo Ltd", "Operations Lead", "priya@contoso-demo.example", "+1 555 0102", "Austin, TX"},
		{"Sam Ortiz", "Fabrikam Demo", "Account Manager", "sam@fabrikam-demo.example", "+1 555 0103", "Portland, OR"},
		{"Jonas Müller", "Müller Logistik GmbH", "Geschäftsführer", "jonas@example.de", "+49 89 555 0104", "München"},
		{"Northwind Support", "Northwind Traders", "", "support@northwind.example", "+1 555 0100", ""},
	}
	if err := filestore.WriteMeta(root, "People", filestore.Meta{Href: "/store/people/", Name: "People"}); err != nil {
		return err
	}
	for i, p := range people {
		card := "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:demo-contact-" + strconv.Itoa(i) + "\r\nFN:" + p.name + "\r\nORG:" + p.org + "\r\n"
		if p.title != "" {
			card += "TITLE:" + p.title + "\r\n"
		}
		card += "EMAIL;TYPE=work:" + p.email + "\r\nTEL;TYPE=work:" + p.phone + "\r\n"
		if p.city != "" {
			card += "ADR;TYPE=work:;;;" + p.city + ";;;\r\n"
		}
		card += "END:VCARD\r\n"
		if _, err := filestore.WriteItem(root, "People", "demo-contact-"+strconv.Itoa(i)+".vcf", []byte(card)); err != nil {
			return err
		}
	}
	return contacts.Rebuild(ws.Contacts, "store", root, logf)
}

// Home creates a throw-away demo home and returns its path.
func Home() (string, error) {
	return os.MkdirTemp("", "lumanet-demo-")
}
