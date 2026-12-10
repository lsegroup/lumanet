// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"testing"
	"time"

	"lse.group/lumanet/internal/calendar"
)

// The same meeting once as a recurring master in the organiser's time zone and once as a copy in UTC.
func TestDedupeSameInstantInDifferentZones(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tz database")
	}
	master := calendar.Occurrence{Account: "a", Calendar: "cal", Href: "master.ics", Summary: "Weekly", Start: time.Date(2026, 12, 7, 11, 0, 0, 0, ny), End: time.Date(2026, 12, 7, 13, 0, 0, 0, ny)}
	copyUTC := calendar.Occurrence{Account: "a", Calendar: "cal", Href: "odoo-1.ics", Summary: "Weekly", Start: time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)}
	got := dedupeOccurrences([]calendar.Occurrence{master, copyUTC})
	if len(got) != 1 || got[0].Href != "master.ics" {
		t.Fatalf("same instant in two zones must show once: %+v", got)
	}
}

func TestDedupeOccurrences(t *testing.T) {
	at := time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)
	sprint := calendar.Occurrence{Account: "a", Calendar: "cal", Href: "master.ics", Summary: "Weekly Sprint", Start: at, End: at.Add(2 * time.Hour)}
	copyOfSprint := sprint
	copyOfSprint.Href = "odoo-101.ics"
	otherCal := sprint
	otherCal.Calendar = "other"
	otherTime := sprint
	otherTime.Start = at.Add(24 * time.Hour)
	otherTitle := sprint
	otherTitle.Summary = "Check-in"
	got := dedupeOccurrences([]calendar.Occurrence{sprint, copyOfSprint, otherCal, otherTime, otherTitle, copyOfSprint})
	if len(got) != 4 || got[0].Href != "master.ics" {
		t.Fatalf("got %d events: %+v", len(got), got)
	}
}
