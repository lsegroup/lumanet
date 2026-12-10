// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"lse.group/lumanet/internal/calendar"
)

// dedupeOccurrences drops events that are exact copies of an earlier one: same
// calendar, title, start, end (as instants: 11:00 New York and 16:00 UTC are the same) and all-day flag. A server can hold the same
// meeting twice (a recurring master and separate copies that Odoo writes); the
// stored files are never touched, the view just shows the meeting once.
func dedupeOccurrences(occ []calendar.Occurrence) []calendar.Occurrence {
	type key struct {
		account, calendar, summary string
		start, end                 int64 // the instant, not the time zone it is written in
		allDay                     bool
	}
	seen := make(map[key]bool, len(occ))
	out := occ[:0:0]
	for _, o := range occ {
		k := key{o.Account, o.Calendar, o.Summary, o.Start.UnixNano(), o.End.UnixNano(), o.AllDay}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, o)
	}
	return out
}
