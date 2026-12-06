// SPDX-License-Identifier: Apache-2.0

package calendar

import (
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

const weekly = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" +
	"BEGIN:VEVENT\r\nUID:w1\r\nDTSTAMP:20261201T000000Z\r\nDTSTART:20261207T100000Z\r\nDTEND:20261207T110000Z\r\n" +
	"RRULE:FREQ=WEEKLY;COUNT=5\r\nEXDATE:20261214T100000Z\r\nSUMMARY:Standup\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nUID:w1\r\nDTSTAMP:20261201T000000Z\r\nRECURRENCE-ID:20261221T100000Z\r\n" +
	"DTSTART:20261222T150000Z\r\nDTEND:20261222T160000Z\r\nSUMMARY:Standup (moved)\r\nEND:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

func mustIndex(t *testing.T, raw string) Event {
	t.Helper()
	cal, err := ical.NewDecoder(strings.NewReader(raw)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	e, err := Index("a", "/u/cal/", "/u/cal/w1.ics", "etag", cal)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestExpandRecurringWithExdateAndOverride(t *testing.T) {
	e := mustIndex(t, weekly)
	if !e.Recurring || e.Summary != "Standup" {
		t.Fatalf("index: %+v", e)
	}
	from := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	to := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	occ, err := Expand(e, from, to)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range occ {
		got = append(got, o.Start.UTC().Format("01-02T15")+" "+o.Summary)
	}
	want := map[string]bool{
		"12-07T10 Standup": true, "12-22T15 Standup (moved)": true, "12-28T10 Standup": true, "01-04T10 Standup": true,
	}
	if len(got) != len(want) {
		t.Fatalf("want %d occurrences, got %d: %v", len(want), len(got), got)
	}
	for _, g := range got {
		if !want[g] {
			t.Fatalf("unexpected occurrence %q in %v (EXDATE 12-14 and replaced 12-21 must be gone)", g, got)
		}
	}
}

func TestExpandSingleEventRange(t *testing.T) {
	e := Event{Account: "a", Summary: "One", Start: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)}
	in, _ := Expand(e, time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC))
	out, _ := Expand(e, time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	if len(in) != 1 || len(out) != 0 {
		t.Fatalf("in=%d out=%d", len(in), len(out))
	}
}
