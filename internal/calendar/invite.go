// SPDX-License-Identifier: Apache-2.0

package calendar

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
)

// Person is an organizer or attendee of an invitation.
type Person struct {
	Name   string `json:"name"`
	Email  string `json:"email"`
	Status string `json:"status,omitempty"` // PARTSTAT: NEEDS-ACTION, ACCEPTED, DECLINED, TENTATIVE
}

// Existing says where an invited event is already saved.
type Existing struct {
	Account  string `json:"account"`
	Calendar string `json:"calendar"` // name of the calendar
	Href     string `json:"href"`
}

// Invite is a calendar event that arrived in a message (an invitation, an update, a cancellation, an answer
// to an invitation, or just an .ics file).
type Invite struct {
	Method      string    `json:"method"` // REQUEST, REPLY, CANCEL, PUBLISH or "" (a plain file)
	UID         string    `json:"uid"`
	Summary     string    `json:"summary"`
	Location    string    `json:"location"`
	Description string    `json:"description"`
	Start       string    `json:"start"` // RFC 3339, or YYYY-MM-DD for an all-day event
	End         string    `json:"end"`   // an all-day event ends the day after its last day
	AllDay      bool      `json:"allDay"`
	Recurrence  string    `json:"recurrence"` // the RRULE, empty for a single event
	Organizer   Person    `json:"organizer"`
	Attendees   []Person  `json:"attendees"`
	Sequence    int       `json:"sequence"`
	Cancelled   bool      `json:"cancelled"`
	Me          *Person   `json:"me,omitempty"`       // the attendee that is one of the user's accounts
	Existing    *Existing `json:"existing,omitempty"` // already in one of the user's calendars
	Raw         string    `json:"-"`
}

func mailtoAddr(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 7 && strings.EqualFold(v[:7], "mailto:") {
		v = v[7:]
	}
	return strings.ToLower(v)
}

func personOf(p ical.Prop) Person {
	return Person{Name: p.Params.Get(ical.ParamCommonName), Email: mailtoAddr(p.Value), Status: strings.ToUpper(p.Params.Get("PARTSTAT"))}
}

// ParseInvite reads an iCalendar file that came with a message.
func ParseInvite(data []byte) (Invite, error) {
	cal, err := ical.NewDecoder(bytes.NewReader(data)).Decode()
	if err != nil {
		return Invite{}, err
	}
	master, _ := masterAndOverrides(cal)
	if master == nil {
		return Invite{}, errors.New("no event in this file")
	}
	start, end, allDay, err := eventTimes(master)
	if err != nil {
		return Invite{}, err
	}
	inv := Invite{Raw: string(data), AllDay: allDay}
	if p := cal.Props.Get(ical.PropMethod); p != nil {
		inv.Method = strings.ToUpper(strings.TrimSpace(p.Value))
	}
	inv.UID, _ = master.Props.Text(ical.PropUID)
	inv.Summary, _ = master.Props.Text(ical.PropSummary)
	inv.Location, _ = master.Props.Text(ical.PropLocation)
	inv.Description, _ = master.Props.Text(ical.PropDescription)
	if allDay {
		inv.Start, inv.End = start.Format("2006-01-02"), end.Format("2006-01-02")
	} else {
		inv.Start, inv.End = start.Format(time.RFC3339), end.Format(time.RFC3339)
	}
	if p := master.Props.Get(ical.PropRecurrenceRule); p != nil {
		inv.Recurrence = p.Value
	}
	if p := master.Props.Get(ical.PropOrganizer); p != nil {
		inv.Organizer = personOf(*p)
	}
	for _, p := range master.Props.Values(ical.PropAttendee) {
		inv.Attendees = append(inv.Attendees, personOf(p))
	}
	if p := master.Props.Get(ical.PropSequence); p != nil {
		fmt.Sscan(p.Value, &inv.Sequence)
	}
	st, _ := master.Props.Text(ical.PropStatus)
	inv.Cancelled = inv.Method == "CANCEL" || strings.EqualFold(st, "CANCELLED")
	return inv, nil
}

// statusFor maps the answer a user picks to the iCalendar participation status.
func statusFor(response string) (string, error) {
	switch response {
	case "accepted":
		return "ACCEPTED", nil
	case "tentative":
		return "TENTATIVE", nil
	case "declined":
		return "DECLINED", nil
	}
	return "", fmt.Errorf("unknown answer %q", response)
}

// StatusFor is statusFor for other packages.
func StatusFor(response string) (string, error) { return statusFor(response) }

func setMyStatus(ev *ical.Event, me Person, status string) {
	found := false
	for _, p := range ev.Props.Values(ical.PropAttendee) {
		if mailtoAddr(p.Value) == strings.ToLower(me.Email) {
			found = true
		}
	}
	if found {
		props := ev.Props[ical.PropAttendee]
		for i := range props {
			if mailtoAddr(props[i].Value) == strings.ToLower(me.Email) {
				props[i].Params.Set("PARTSTAT", status)
			}
		}
		return
	}
	p := ical.NewProp(ical.PropAttendee)
	p.Value = "mailto:" + me.Email
	if me.Name != "" {
		p.Params.Set(ical.ParamCommonName, me.Name)
	}
	p.Params.Set("PARTSTAT", status)
	ev.Props.Add(p)
}

// ForCalendar returns the invitation ready to be saved in a calendar: no METHOD (a stored event has none) and the
// user's own participation status set (empty status keeps what the file says).
func (inv Invite) ForCalendar(me Person, status string) (*ical.Calendar, error) {
	cal, err := ical.NewDecoder(strings.NewReader(inv.Raw)).Decode()
	if err != nil {
		return nil, err
	}
	cal.Props.Del(ical.PropMethod)
	if cal.Props.Get(ical.PropVersion) == nil {
		cal.Props.SetText(ical.PropVersion, "2.0")
	}
	if cal.Props.Get(ical.PropProductID) == nil {
		cal.Props.SetText(ical.PropProductID, "-//LSE Group//lumanet//EN")
	}
	if status != "" && me.Email != "" {
		for _, child := range cal.Children {
			if child.Name == ical.CompEvent {
				setMyStatus(&ical.Event{Component: child}, me, status)
			}
		}
	}
	return cal, nil
}

// ReplyICS is the answer to an invitation, as the iCalendar part of the e-mail to the organizer (RFC 5546 REPLY).
func (inv Invite) ReplyICS(me Person, status string) (string, error) {
	orig, err := ical.NewDecoder(strings.NewReader(inv.Raw)).Decode()
	if err != nil {
		return "", err
	}
	master, _ := masterAndOverrides(orig)
	if master == nil {
		return "", errors.New("no event in this invitation")
	}
	start, end, allDay, err := eventTimes(master)
	if err != nil {
		return "", err
	}
	ev := ical.NewEvent()
	ev.Props.SetText(ical.PropUID, inv.UID)
	ev.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	writeTime(ev, ical.PropDateTimeStart, start, allDay)
	writeTime(ev, ical.PropDateTimeEnd, end, allDay)
	if inv.Summary != "" {
		ev.Props.SetText(ical.PropSummary, inv.Summary)
	}
	if p := master.Props.Get(ical.PropSequence); p != nil {
		sp := ical.NewProp(ical.PropSequence)
		sp.SetValueType(ical.ValueInt)
		sp.Value = p.Value
		ev.Props.Set(sp)
	}
	if p := master.Props.Get(ical.PropOrganizer); p != nil {
		ev.Props.Set(p)
	}
	setMyStatus(ev, me, status)
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//LSE Group//lumanet//EN")
	cal.Props.SetText(ical.PropMethod, "REPLY")
	cal.Children = append(cal.Children, ev.Component)
	var out bytes.Buffer
	if err := ical.NewEncoder(&out).Encode(cal); err != nil {
		return "", err
	}
	return out.String(), nil
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._@-]`)

// FindByUID lists the saved events with this UID, in any calendar.
func (s *Store) FindByUID(uid string) ([]Event, error) {
	if uid == "" {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT account, calendar, href, etag, uid, summary FROM cal_events WHERE uid = ?`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Account, &e.Calendar, &e.Href, &e.ETag, &e.UID, &e.Summary); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CollectionName is the display name of a calendar.
func (s *Store) CollectionName(account, href string) string { return s.collectionName(account, href) }

// Import saves an invitation in the chosen calendar of the account. An event with the same UID in that calendar is
// updated (only if it is unchanged on the server); otherwise a new one is created and an existing file is never
// overwritten. It re-syncs afterwards.
func Import(ctx context.Context, hc webdav.HTTPClient, davURL, account string, st *Store, calendarHref string, cal *ical.Calendar, uid string, logf Logf) error {
	cols, err := st.Collections(account)
	if err != nil {
		return err
	}
	var target *Collection
	for i := range cols {
		if cols[i].Href == calendarHref {
			target = &cols[i]
		}
	}
	if target == nil {
		return fmt.Errorf("unknown calendar %q (run sync first)", calendarHref)
	}
	path := target.Href + strings.Trim(unsafeName.ReplaceAllString(uid, "_"), ".") + ".ics"
	if uid == "" {
		return errors.New("the invitation has no id")
	}
	opts := &caldav.PutCalendarObjectOptions{IfNoneMatch: webdav.ConditionalMatch("*")}
	if existing, _ := st.FindByUID(uid); len(existing) > 0 {
		for _, e := range existing {
			if e.Account == account && e.Calendar == target.Href {
				path = e.Href
				opts = &caldav.PutCalendarObjectOptions{}
				if e.ETag != "" {
					opts.IfMatch = webdav.ConditionalMatch(`"` + strings.Trim(e.ETag, `"`) + `"`)
				}
			}
		}
	}
	cl, err := newClient(hc, davURL)
	if err != nil {
		return err
	}
	if _, err := cl.PutCalendarObject(ctx, path, cal, opts); err != nil {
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
