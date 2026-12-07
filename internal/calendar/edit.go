// SPDX-License-Identifier: Apache-2.0

package calendar

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
)

var (
	ErrConflict   = errors.New("this event was changed somewhere else; synchronise and try again")
	ErrNotFound   = errors.New("no such event")
	ErrHasExcepts = errors.New("this repeating event has exceptions, so its time cannot be moved here yet; change the title or place, or delete it")
)

// EventEdit is the new content of an existing event. Start and End describe the
// occurrence the user edited; for a repeating event the whole series moves by
// the same amount.
type EventEdit struct {
	Title    string
	Location string
	Start    time.Time
	End      time.Time
	AllDay   bool
	// OccurrenceStart is where the edited occurrence started before the change.
	OccurrenceStart time.Time
}

func isPreconditionFailed(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "412") || strings.Contains(strings.ToLower(err.Error()), "precondition"))
}

// writeTime sets DTSTART or DTEND, keeping the zone of the original property
// (a repeating event bound to a time zone must stay bound to it).
func writeTime(ev *ical.Event, name string, t time.Time, allDay bool) {
	old := ev.Props.Get(name)
	if allDay {
		ev.Props.SetDate(name, t)
		return
	}
	if old != nil {
		if tz := old.Params.Get(ical.ParamTimezoneID); tz != "" {
			if loc, err := time.LoadLocation(tz); err == nil {
				p := ical.NewProp(name)
				p.SetValueType(ical.ValueDateTime)
				p.Value = t.In(loc).Format("20060102T150405")
				p.Params.Set(ical.ParamTimezoneID, tz)
				ev.Props.Set(p)
				return
			}
		}
	}
	ev.Props.SetDateTime(name, t.UTC())
}

// Edit changes an event on the server (only if it is unchanged there) and re-syncs.
func Edit(ctx context.Context, hc webdav.HTTPClient, davURL, account, href string, st *Store, e EventEdit, logf Logf) error {
	stored, err := st.Get(account, href)
	if err != nil {
		return ErrNotFound
	}
	cal, err := ical.NewDecoder(strings.NewReader(stored.Raw)).Decode()
	if err != nil {
		return fmt.Errorf("the stored event cannot be read: %w", err)
	}
	master, overrides := masterAndOverrides(cal)
	if master == nil {
		return ErrNotFound
	}
	if strings.TrimSpace(e.Title) == "" {
		return errors.New("the event needs a title")
	}
	if !e.End.After(e.Start) && !(e.AllDay && !e.End.Before(e.Start)) {
		return errors.New("the event must end after it starts")
	}

	oldStart, _, _, err := eventTimes(master)
	if err != nil {
		return err
	}
	dur := e.End.Sub(e.Start)
	recurring := master.Props.Get(ical.PropRecurrenceRule) != nil || master.Props.Get(ical.PropRecurrenceDates) != nil

	newStart, newEnd := e.Start, e.End
	if recurring {
		occ := e.OccurrenceStart
		if occ.IsZero() {
			occ = oldStart
		}
		delta := e.Start.Sub(occ)
		if delta != 0 && (len(overrides) > 0 || master.Props.Get(ical.PropExceptionDates) != nil || master.Props.Get(ical.PropRecurrenceDates) != nil) {
			return ErrHasExcepts
		}
		newStart = oldStart.Add(delta)
		newEnd = newStart.Add(dur)
		if e.AllDay {
			newEnd = newStart.AddDate(0, 0, int(dur.Hours()/24+0.5))
		}
	} else if e.AllDay {
		newEnd = e.End
	}

	master.Props.SetText(ical.PropSummary, strings.TrimSpace(e.Title))
	if strings.TrimSpace(e.Location) == "" {
		master.Props.Del(ical.PropLocation)
	} else {
		master.Props.SetText(ical.PropLocation, strings.TrimSpace(e.Location))
	}
	writeTime(master, ical.PropDateTimeStart, newStart, e.AllDay)
	master.Props.Del(ical.PropDuration)
	writeTime(master, ical.PropDateTimeEnd, newEnd, e.AllDay)
	master.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	seq := 0
	if p := master.Props.Get(ical.PropSequence); p != nil {
		fmt.Sscan(p.Value, &seq)
	}
	sp := ical.NewProp(ical.PropSequence) // an integer: SetText would add a bogus VALUE=TEXT
	sp.SetValueType(ical.ValueInt)
	sp.Value = fmt.Sprint(seq + 1)
	master.Props.Set(sp)

	cl, err := newClient(hc, davURL)
	if err != nil {
		return err
	}
	opts := &caldav.PutCalendarObjectOptions{}
	if stored.ETag != "" {
		opts.IfMatch = webdav.ConditionalMatch(`"` + strings.Trim(stored.ETag, `"`) + `"`)
	}
	if _, err := cl.PutCalendarObject(ctx, href, cal, opts); err != nil {
		if isPreconditionFailed(err) {
			return ErrConflict
		}
		return fmt.Errorf("save event: %w", err)
	}
	if err := Sync(ctx, hc, davURL, account, st, logf); err != nil {
		return fmt.Errorf("event saved, but re-sync failed: %w", err)
	}
	return nil
}

// Remove deletes an event (a repeating event: the whole series) on the server
// if it is unchanged there, and re-syncs.
func Remove(ctx context.Context, hc webdav.HTTPClient, davURL, account, href string, st *Store, logf Logf) error {
	stored, err := st.Get(account, href)
	if err != nil {
		return ErrNotFound
	}
	cl, err := webdav.NewClient(hc, davURL)
	if err != nil {
		return err
	}
	opts := &webdav.RemoveAllOptions{}
	if stored.ETag != "" {
		opts.IfMatch = webdav.ConditionalMatch(`"` + strings.Trim(stored.ETag, `"`) + `"`)
	}
	if err := cl.RemoveAll(ctx, href, opts); err != nil {
		if isPreconditionFailed(err) {
			return ErrConflict
		}
		return fmt.Errorf("delete event: %w", err)
	}
	if err := st.Delete(account, href); err != nil {
		return err
	}
	return nil
}
