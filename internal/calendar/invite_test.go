// SPDX-License-Identifier: Apache-2.0

package calendar

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/emersion/go-ical"
	_ "modernc.org/sqlite"
)

const googleInvite = "BEGIN:VCALENDAR\r\nPRODID:-//Google Inc//Google Calendar//EN\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\n" +
	"BEGIN:VEVENT\r\nUID:abc123@google.com\r\nDTSTAMP:20261201T000000Z\r\nDTSTART:20261211T150000Z\r\nDTEND:20261211T153000Z\r\n" +
	"SUMMARY:Clinic review\r\nLOCATION:Room 4\r\nDESCRIPTION:Bring the numbers\r\nSEQUENCE:2\r\n" +
	"ORGANIZER;CN=Martin Warner:mailto:Martin.Warner@example.com\r\n" +
	"ATTENDEE;CN=Olaf;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:obecker@lumanet.info\r\n" +
	"ATTENDEE;CN=Dana;PARTSTAT=ACCEPTED:mailto:dana@example.com\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

func TestParseInvite(t *testing.T) {
	inv, err := ParseInvite([]byte(googleInvite))
	if err != nil {
		t.Fatal(err)
	}
	if inv.Method != "REQUEST" || inv.UID != "abc123@google.com" || inv.Summary != "Clinic review" || inv.Location != "Room 4" || inv.Sequence != 2 {
		t.Fatalf("%+v", inv)
	}
	if inv.Organizer.Email != "martin.warner@example.com" || inv.Organizer.Name != "Martin Warner" || len(inv.Attendees) != 2 || inv.Attendees[0].Status != "NEEDS-ACTION" {
		t.Fatalf("people: %+v %+v", inv.Organizer, inv.Attendees)
	}
	if inv.AllDay || !strings.HasPrefix(inv.Start, "2026-12-11T15:00:00") || inv.Cancelled {
		t.Fatalf("time: %+v", inv)
	}
	if _, err := ParseInvite([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VTODO\r\nUID:x\r\nEND:VTODO\r\nEND:VCALENDAR\r\n")); err == nil {
		t.Error("a file without an event must be refused")
	}
	if c, _ := ParseInvite([]byte(strings.Replace(googleInvite, "METHOD:REQUEST", "METHOD:CANCEL", 1))); !c.Cancelled {
		t.Error("METHOD:CANCEL must be reported as cancelled")
	}
}

func TestForCalendarSetsMyStatusAndDropsMethod(t *testing.T) {
	inv, _ := ParseInvite([]byte(googleInvite))
	cal, err := inv.ForCalendar(Person{Name: "Olaf", Email: "obecker@lumanet.info"}, "ACCEPTED")
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := ical.NewEncoder(&out).Encode(cal); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if strings.Contains(s, "METHOD") || !strings.Contains(s, "PARTSTAT=ACCEPTED") || !strings.Contains(s, "PARTSTAT=ACCEPTED") || strings.Contains(s, "NEEDS-ACTION") {
		t.Errorf("stored invitation:\n%s", s)
	}
	// someone who was not on the list (a forwarded invitation) is added with the chosen status
	cal2, _ := inv.ForCalendar(Person{Email: "other@lumanet.info"}, "TENTATIVE")
	out.Reset()
	ical.NewEncoder(&out).Encode(cal2)
	if !strings.Contains(out.String(), "mailto:other@lumanet.info") || !strings.Contains(out.String(), "PARTSTAT=TENTATIVE") {
		t.Errorf("added attendee:\n%s", out.String())
	}
}

func TestReplyICS(t *testing.T) {
	inv, _ := ParseInvite([]byte(googleInvite))
	rep, err := inv.ReplyICS(Person{Name: "Olaf", Email: "obecker@lumanet.info"}, "DECLINED")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"METHOD:REPLY", "UID:abc123@google.com", "PARTSTAT=DECLINED", "mailto:obecker@lumanet.info", "ORGANIZER", "SEQUENCE:2", "DTSTART:20261211T150000Z"} {
		if !strings.Contains(rep, want) {
			t.Errorf("reply lacks %q:\n%s", want, rep)
		}
	}
	if strings.Contains(rep, "dana@example.com") || strings.Contains(rep, "Bring the numbers") {
		t.Errorf("a reply carries only my own answer:\n%s", rep)
	}
}

func TestFindByUID(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	st, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	e := mustIndex(t, weekly)
	if err := st.Put(e); err != nil {
		t.Fatal(err)
	}
	got, err := st.FindByUID("w1")
	if err != nil || len(got) != 1 || got[0].Calendar != "/u/cal/" || got[0].Href != "/u/cal/w1.ics" {
		t.Fatalf("%v %+v", err, got)
	}
	if none, _ := st.FindByUID("nope"); len(none) != 0 {
		t.Error("unknown uid")
	}
}
