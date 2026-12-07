// SPDX-License-Identifier: Apache-2.0

package calendar

import (
	"bytes"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// Occurrence is one concrete instance of an event inside a queried range.
type Occurrence struct {
	Account  string
	Calendar string
	Href     string
	Summary  string
	Location string
	Start    time.Time
	End      time.Time
	AllDay   bool
}

func masterAndOverrides(cal *ical.Calendar) (master *ical.Event, overrides []*ical.Event) {
	for _, child := range cal.Children {
		if child.Name != ical.CompEvent {
			continue
		}
		ev := &ical.Event{Component: child}
		if ev.Props.Get(ical.PropRecurrenceID) != nil {
			overrides = append(overrides, ev)
		} else if master == nil {
			master = ev
		}
	}
	if master == nil && len(overrides) > 0 {
		master, overrides = overrides[0], overrides[1:]
	}
	return master, overrides
}

func eventTimes(ev *ical.Event) (start, end time.Time, allDay bool, err error) {
	ev = withIANAZones(ev)
	start, err = ev.DateTimeStart(time.Local)
	if err != nil {
		return
	}
	if p := ev.Props.Get(ical.PropDateTimeStart); p != nil && p.ValueType() == ical.ValueDate {
		allDay = true
	}
	end, err = ev.DateTimeEnd(time.Local)
	if err != nil || end.Before(start) {
		end, err = start, nil
	}
	return
}

// Index turns a calendar resource into its indexed Event. Resources without a
// usable VEVENT (tasks, journals) return an error and are skipped by sync.
func Index(account, calendarHref, href, etag string, cal *ical.Calendar) (Event, error) {
	master, _ := masterAndOverrides(cal)
	if master == nil {
		return Event{}, errors.New("no VEVENT")
	}
	start, end, allDay, err := eventTimes(master)
	if err != nil {
		return Event{}, err
	}
	var raw bytes.Buffer
	if err := ical.NewEncoder(&raw).Encode(cal); err != nil {
		return Event{}, err
	}
	uid, _ := master.Props.Text(ical.PropUID)
	summary, _ := master.Props.Text(ical.PropSummary)
	location, _ := master.Props.Text(ical.PropLocation)
	return Event{
		Account: account, Calendar: calendarHref, Href: href, ETag: etag,
		UID: uid, Summary: summary, Location: location,
		Start: start, End: end, AllDay: allDay,
		Recurring: master.Props.Get(ical.PropRecurrenceRule) != nil || master.Props.Get(ical.PropRecurrenceDates) != nil,
		Raw:       raw.String(),
	}, nil
}

func occurrence(e Event, ev *ical.Event, start, end time.Time, allDay bool) Occurrence {
	summary, _ := ev.Props.Text(ical.PropSummary)
	location, _ := ev.Props.Text(ical.PropLocation)
	return Occurrence{Account: e.Account, Calendar: e.Calendar, Href: e.Href, Summary: summary,
		Location: location, Start: start, End: end, AllDay: allDay}
}

func cancelled(ev *ical.Event) bool {
	s, _ := ev.Props.Text(ical.PropStatus)
	return strings.EqualFold(s, "CANCELLED")
}

// Expand returns the occurrences of e that overlap [from, to). Recurring
// events are expanded from RRULE/RDATE/EXDATE; RECURRENCE-ID overrides replace
// or move single instances.
func Expand(e Event, from, to time.Time) ([]Occurrence, error) {
	overlaps := func(s, en time.Time) bool { return s.Before(to) && (en.After(from) || en.Equal(from) && s.Equal(en)) }

	if !e.Recurring {
		if overlaps(e.Start, e.End) {
			return []Occurrence{{Account: e.Account, Calendar: e.Calendar, Href: e.Href, Summary: e.Summary,
				Location: e.Location, Start: e.Start, End: e.End, AllDay: e.AllDay}}, nil
		}
		return nil, nil
	}

	cal, err := ical.NewDecoder(strings.NewReader(e.Raw)).Decode()
	if err != nil {
		return nil, err
	}
	master, overrides := masterAndOverrides(cal)
	if master == nil {
		return nil, errors.New("no VEVENT")
	}
	mStart, mEnd, allDay, err := eventTimes(master)
	if err != nil {
		return nil, err
	}
	dur := mEnd.Sub(mStart)

	replaced := map[int64]bool{}
	var out []Occurrence
	for _, ov := range overrides {
		rid, err := withIANAZones(ov).Props.DateTime(ical.PropRecurrenceID, time.Local)
		if err != nil {
			continue
		}
		replaced[rid.Unix()] = true
		if cancelled(ov) {
			continue
		}
		s, en, ad, err := eventTimes(ov)
		if err == nil && overlaps(s, en) {
			out = append(out, occurrence(e, ov, s, en, ad))
		}
	}

	set, err := withIANAZones(master).RecurrenceSet(time.Local)
	if err != nil {
		return nil, err
	}
	if set != nil {
		for _, t := range set.Between(from.Add(-dur), to, true) {
			if replaced[t.Unix()] || cancelled(master) {
				continue
			}
			if overlaps(t, t.Add(dur)) {
				out = append(out, occurrence(e, master, t, t.Add(dur), allDay))
			}
		}
	}
	return out, nil
}

// Agenda expands the candidate events into a time-ordered list.
func Agenda(events []Event, from, to time.Time) ([]Occurrence, []error) {
	var out []Occurrence
	var errs []error
	for _, e := range events {
		occ, err := Expand(e, from, to)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, occ...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, errs
}
