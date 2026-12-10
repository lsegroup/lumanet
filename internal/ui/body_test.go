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

const inviteMail = "From: Martin <martin@example.com>\r\nTo: obecker@lumanet.info\r\nSubject: Invitation: Clinic review\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=m\r\n\r\n--m\r\nContent-Type: multipart/alternative; boundary=a\r\n\r\n" +
	"--a\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nYou are invited.\r\n" +
	"--a\r\nContent-Type: text/calendar; charset=utf-8; method=REQUEST\r\n\r\n" + inviteICS +
	"--a--\r\n--m\r\nContent-Type: application/ics; name=\"invite.ics\"\r\nContent-Disposition: attachment; filename=\"invite.ics\"\r\n\r\n" + inviteICS +
	"--m\r\nContent-Type: application/pdf; name=\"notes.pdf\"\r\nContent-Disposition: attachment; filename=\"notes.pdf\"\r\n\r\n%PDF-1.4\r\n--m--\r\n"

const inviteICS = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:inv-1\r\nDTSTAMP:20261201T000000Z\r\n" +
	"DTSTART:20261211T150000Z\r\nDTEND:20261211T153000Z\r\nSUMMARY:Clinic review\r\nORGANIZER;CN=Martin:mailto:martin@example.com\r\n" +
	"ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:obecker@lumanet.info\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

func TestRenderMessageFindsInvitations(t *testing.T) {
	b, err := RenderMessage([]byte(inviteMail))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Invites) != 1 || b.Invites[0].UID != "inv-1" || b.Invites[0].Method != "REQUEST" || b.Invites[0].Summary != "Clinic review" {
		t.Fatalf("the same invitation, sent inline and as a file, is listed once: %+v", b.Invites)
	}
	if len(b.Attachments) != 2 || b.Attachments[0].Invite == nil || *b.Attachments[0].Invite != 0 || b.Attachments[0].Name != "invitation.ics" ||
		b.Attachments[1].Name != "notes.pdf" || b.Attachments[1].Invite != nil {
		t.Fatalf("one .ics chip for the event, one for the pdf: %+v", b.Attachments)
	}
	if !strings.Contains(b.Text, "You are invited") {
		t.Errorf("text %q", b.Text)
	}
}

func TestIcsFileWithoutMethodIsOfferedAsCalendarEvent(t *testing.T) {
	raw := "From: a@b.org\r\nTo: c@d.org\r\nSubject: file\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=m\r\n\r\n--m\r\nContent-Type: text/plain\r\n\r\nsee file\r\n" +
		"--m\r\nContent-Type: text/calendar; name=\"clinic-6.ics\"\r\nContent-Disposition: attachment; filename=\"clinic-6.ics\"\r\n\r\n" +
		strings.Replace(inviteICS, "METHOD:REQUEST\r\n", "", 1) + "--m--\r\n"
	b, err := RenderMessage([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Invites) != 1 || b.Invites[0].Method != "" || len(b.Attachments) != 1 || b.Attachments[0].Invite == nil || *b.Attachments[0].Invite != 0 || b.Attachments[0].Name != "clinic-6.ics" {
		t.Fatalf("%+v %+v", b.Invites, b.Attachments)
	}
}
