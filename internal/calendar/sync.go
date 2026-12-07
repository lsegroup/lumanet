// SPDX-License-Identifier: Apache-2.0

package calendar

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/google/uuid"

	"lse.group/lumanet/internal/auth"
	"lse.group/lumanet/internal/dav"
)

type Logf func(format string, args ...any)

func newClient(hc webdav.HTTPClient, davURL string) (*caldav.Client, error) {
	return caldav.NewClient(hc, davURL)
}

func supportsEvents(c caldav.Calendar) bool {
	return len(c.SupportedComponentSet) == 0 || slices.Contains(c.SupportedComponentSet, ical.CompEvent)
}

var fullData = caldav.CalendarCompRequest{Name: ical.CompCalendar, AllProps: true, AllComps: true}

// Sync mirrors every event calendar of the account into the store using
// sync-collection (RFC 6578), falling back to a full resync when the server
// rejects the stored token.
func Sync(ctx context.Context, hc webdav.HTTPClient, davURL, account string, st *Store, logf Logf) error {
	cl, err := newClient(hc, davURL)
	if err != nil {
		return err
	}
	principal, err := dav.Principal(ctx, hc, davURL, cl.FindCurrentUserPrincipal)
	if err != nil {
		return fmt.Errorf("find principal: %w", err)
	}
	home, err := cl.FindCalendarHomeSet(ctx, principal)
	if err != nil {
		return fmt.Errorf("find calendar home: %w", err)
	}
	cals, err := cl.FindCalendars(ctx, home)
	if err != nil {
		return fmt.Errorf("list calendars: %w", err)
	}
	for _, c := range cals {
		if !supportsEvents(c) {
			continue
		}
		if err := st.UpsertCollection(account, c.Path, c.Name, c.Color); err != nil {
			return err
		}
		if err := syncCalendar(ctx, cl, account, c, st, logf); err != nil {
			return fmt.Errorf("calendar %q: %w", c.Name, err)
		}
	}
	return nil
}

func syncCalendar(ctx context.Context, cl *caldav.Client, account string, c caldav.Calendar, st *Store, logf Logf) error {
	cols, err := st.Collections(account)
	if err != nil {
		return err
	}
	var token string
	for _, col := range cols {
		if col.Href == c.Path {
			token = col.SyncToken
		}
	}

	res, err := cl.SyncCollection(ctx, c.Path, &caldav.SyncQuery{CompRequest: fullData, SyncToken: token})
	if err != nil && auth.IsRejected(err) {
		return err
	}
	if err != nil && token != "" {
		logf("%s/%s: incremental sync not possible, reading the whole list again", account, c.Name)
		if err := st.ClearCollection(account, c.Path); err != nil {
			return err
		}
		res, err = cl.SyncCollection(ctx, c.Path, &caldav.SyncQuery{CompRequest: fullData})
	}
	if err != nil {
		return auth.Readable(err)
	}

	for _, href := range res.Deleted {
		if err := st.Delete(account, href); err != nil {
			return err
		}
	}
	updated, err := withData(ctx, cl, c.Path, res.Updated)
	if err != nil {
		return err
	}
	skipped := 0
	for _, obj := range updated {
		ev, err := Index(account, c.Path, obj.Path, obj.ETag, obj.Data)
		if err != nil {
			skipped++
			continue
		}
		if err := st.Put(ev); err != nil {
			return err
		}
	}
	if err := st.SetSyncToken(account, c.Path, res.SyncToken); err != nil {
		return err
	}
	logf("%s/%s: %d updated, %d removed, %d skipped (not events)", account, c.Name, len(updated)-skipped, len(res.Deleted), skipped)
	return nil
}

// withData fetches the events of sync-report entries that came back without
// calendar data.
func withData(ctx context.Context, cl *caldav.Client, calendar string, objs []caldav.CalendarObject) ([]caldav.CalendarObject, error) {
	var out []caldav.CalendarObject
	var need []string
	for _, o := range objs {
		if o.Data != nil {
			out = append(out, o)
		} else {
			need = append(need, o.Path)
		}
	}
	for i := 0; i < len(need); i += 100 {
		got, err := cl.MultiGetCalendar(ctx, calendar, &caldav.CalendarMultiGet{
			Paths: need[i:min(i+100, len(need))], CompRequest: fullData,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

type NewEvent struct {
	Calendar string // collection name or href
	Title    string
	Location string
	Start    time.Time
	End      time.Time
	AllDay   bool
}

// Create writes a new event to the server and re-syncs that account.
func Create(ctx context.Context, hc webdav.HTTPClient, davURL, account string, st *Store, ne NewEvent, logf Logf) (string, error) {
	cols, err := st.Collections(account)
	if err != nil {
		return "", err
	}
	var target *Collection
	for i := range cols {
		if cols[i].Href == ne.Calendar || cols[i].Name == ne.Calendar {
			target = &cols[i]
		}
	}
	if target == nil {
		return "", fmt.Errorf("unknown calendar %q (run sync first)", ne.Calendar)
	}

	uid := uuid.NewString()
	ev := ical.NewEvent()
	ev.Props.SetText(ical.PropUID, uid)
	ev.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	if ne.AllDay {
		ev.Props.SetDate(ical.PropDateTimeStart, ne.Start)
		ev.Props.SetDate(ical.PropDateTimeEnd, ne.End)
	} else {
		ev.Props.SetDateTime(ical.PropDateTimeStart, ne.Start.UTC())
		ev.Props.SetDateTime(ical.PropDateTimeEnd, ne.End.UTC())
	}
	ev.Props.SetText(ical.PropSummary, ne.Title)
	if ne.Location != "" {
		ev.Props.SetText(ical.PropLocation, ne.Location)
	}
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//LSE Group//lumanet//EN")
	cal.Children = append(cal.Children, ev.Component)

	var check bytes.Buffer
	if err := ical.NewEncoder(&check).Encode(cal); err != nil {
		return "", err
	}

	cl, err := newClient(hc, davURL)
	if err != nil {
		return "", err
	}
	path := target.Href + uid + ".ics"
	if _, err := cl.PutCalendarObject(ctx, path, cal, nil); err != nil {
		return "", fmt.Errorf("create event: %w", err)
	}
	if err := Sync(ctx, hc, davURL, account, st, logf); err != nil {
		return uid, fmt.Errorf("event created but re-sync failed: %w", err)
	}
	return uid, nil
}
