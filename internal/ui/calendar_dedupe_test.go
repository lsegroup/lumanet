// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"testing"
	"time"

	"lse.group/lumanet/internal/calendar"
)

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
