// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-webdav"

	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/calendar"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/contacts"
)

// davTarget returns the account and a DAV client for a write, or answers the request.
func (s *Server) davTarget(w http.ResponseWriter, name string) (*config.File, config.Account, webdav.HTTPClient, bool) {
	if s.demo {
		fail(w, 400, "Demo mode: nothing is saved.")
		return nil, config.Account{}, nil, false
	}
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return nil, config.Account{}, nil, false
	}
	a := cfg.Find(name)
	switch {
	case a == nil || a.DAVURL == "":
		fail(w, 404, "This account has no calendar and contacts server.")
		return nil, config.Account{}, nil, false
	case a.AuthBlocked:
		fail(w, 409, "This account is blocked after a failed login. Fix its password under Settings → Accounts.")
		return nil, config.Account{}, nil, false
	}
	hc, err := app.DAVHTTP(*a)
	if err != nil {
		fail(w, 500, err.Error())
		return nil, config.Account{}, nil, false
	}
	return cfg, *a, hc, true
}

// davFailed answers a failed write; it reports whether there was an error.
func (s *Server) davFailed(w http.ResponseWriter, cfg *config.File, acct config.Account, err error) bool {
	switch {
	case err == nil:
		return false
	case app.IsAuthError(err):
		app.BlockAccount(cfg, acct.Name)
		fail(w, 401, "The server rejected the password. The account is blocked so it does not get locked; fix it under Settings → Accounts.")
	case errors.Is(err, calendar.ErrConflict), errors.Is(err, contacts.ErrConflict), errors.Is(err, calendar.ErrHasExcepts):
		fail(w, 409, err.Error())
	case errors.Is(err, calendar.ErrNotFound), errors.Is(err, contacts.ErrNotFound):
		fail(w, 404, err.Error())
	default:
		fail(w, 502, err.Error())
	}
	return true
}

type eventInput struct {
	Account         string `json:"account"`
	Calendar        string `json:"calendar"` // collection href (new events)
	Href            string `json:"href"`     // the event (changes and deletes)
	Title           string `json:"title"`
	Location        string `json:"location"`
	Start           string `json:"start"` // RFC 3339, or YYYY-MM-DD for all-day
	End             string `json:"end"`
	AllDay          bool   `json:"allDay"`
	OccurrenceStart string `json:"occurrenceStart"`
}

func parseWhen(s string, allDay bool) (time.Time, error) {
	if allDay {
		return time.ParseInLocation("2006-01-02", s, time.UTC)
	}
	return time.Parse(time.RFC3339, s)
}

func (in eventInput) times() (start, end, occ time.Time, err error) {
	if start, err = parseWhen(in.Start, in.AllDay); err != nil {
		return
	}
	if end, err = parseWhen(in.End, in.AllDay); err != nil {
		return
	}
	if in.OccurrenceStart != "" {
		occ, err = parseWhen(in.OccurrenceStart, in.AllDay)
	}
	return
}

func (s *Server) handleEvent(w http.ResponseWriter, r *http.Request) {
	var in eventInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		fail(w, 400, "Bad request.")
		return
	}
	start, end, occ, err := in.times()
	if err != nil {
		fail(w, 400, "The date or time is not valid.")
		return
	}
	if strings.TrimSpace(in.Title) == "" {
		fail(w, 400, "The event needs a title.")
		return
	}
	if end.Before(start) || (!in.AllDay && !end.After(start)) {
		fail(w, 400, "The event must end after it starts.")
		return
	}
	cfg, acct, hc, ok := s.davTarget(w, in.Account)
	if !ok {
		return
	}
	s.davMu.Lock()
	defer s.davMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	logf := func(string, ...any) {}
	if in.Href == "" {
		if in.AllDay { // the end of an all-day event is exclusive: a one-day event ends the next day
			if !end.After(start) {
				end = start.AddDate(0, 0, 1)
			}
		}
		_, err = calendar.Create(ctx, hc, acct.DAVURL, acct.Name, s.ws.Calendar, calendar.NewEvent{
			Calendar: in.Calendar, Title: in.Title, Location: in.Location, Start: start, End: end, AllDay: in.AllDay}, logf)
	} else {
		if in.AllDay && !end.After(start) {
			end = start.AddDate(0, 0, 1)
		}
		err = calendar.Edit(ctx, hc, acct.DAVURL, acct.Name, in.Href, s.ws.Calendar, calendar.EventEdit{
			Title: in.Title, Location: in.Location, Start: start, End: end, AllDay: in.AllDay, OccurrenceStart: occ}, logf)
	}
	if s.davFailed(w, cfg, acct, err) {
		return
	}
	writeJSON(w, 200, map[string]string{"saved": "ok"})
}

func (s *Server) handleEventDelete(w http.ResponseWriter, r *http.Request) {
	var in eventInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil || in.Href == "" {
		fail(w, 400, "Bad request.")
		return
	}
	cfg, acct, hc, ok := s.davTarget(w, in.Account)
	if !ok {
		return
	}
	s.davMu.Lock()
	defer s.davMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if s.davFailed(w, cfg, acct, calendar.Remove(ctx, hc, acct.DAVURL, acct.Name, in.Href, s.ws.Calendar, func(string, ...any) {})) {
		return
	}
	writeJSON(w, 200, map[string]string{"deleted": "ok"})
}

type contactInput struct {
	ID      int64    `json:"id"`      // existing contact (changes and deletes)
	Account string   `json:"account"` // new contacts
	Book    string   `json:"book"`    // address book href or name (new contacts)
	Name    string   `json:"name"`
	Org     string   `json:"org"`
	Title   string   `json:"title"`
	Note    string   `json:"note"`
	Emails  []string `json:"emails"`
	Phones  []string `json:"phones"`
}

func (s *Server) handleContactSave(w http.ResponseWriter, r *http.Request) {
	var in contactInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		fail(w, 400, "Bad request.")
		return
	}
	if len(in.Emails) > 20 || len(in.Phones) > 20 {
		fail(w, 400, "Too many email addresses or phone numbers.")
		return
	}
	account := in.Account
	var existing contacts.Contact
	if in.ID != 0 {
		c, err := s.ws.Contacts.Get(in.ID)
		if err != nil {
			fail(w, 404, "No such contact.")
			return
		}
		existing, account = c, c.Account
	}
	cfg, acct, hc, ok := s.davTarget(w, account)
	if !ok {
		return
	}
	s.davMu.Lock()
	defer s.davMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	logf := func(string, ...any) {}
	var err error
	if in.ID == 0 {
		if strings.TrimSpace(in.Name) == "" && len(in.Emails) == 0 {
			fail(w, 400, "The contact needs a name or an email address.")
			return
		}
		book := in.Book
		if book == "" {
			book = "Contacts"
		}
		_, err = contacts.CreateIn(ctx, hc, acct.DAVURL, acct.Name, s.ws.Contacts, contacts.NewContact{
			Book: book, Name: in.Name, Org: in.Org, Emails: in.Emails, Phones: in.Phones}, logf)
	} else {
		err = contacts.Edit(ctx, hc, acct.DAVURL, acct.Name, existing.Href, s.ws.Contacts, contacts.ContactEdit{
			Name: in.Name, Org: in.Org, Title: in.Title, Note: in.Note, Emails: in.Emails, Phones: in.Phones}, logf)
	}
	if s.davFailed(w, cfg, acct, err) {
		return
	}
	writeJSON(w, 200, map[string]string{"saved": "ok"})
}

func (s *Server) handleContactDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, 400, "bad id")
		return
	}
	c, err := s.ws.Contacts.Get(id)
	if err != nil {
		fail(w, 404, "No such contact.")
		return
	}
	cfg, acct, hc, ok := s.davTarget(w, c.Account)
	if !ok {
		return
	}
	s.davMu.Lock()
	defer s.davMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if s.davFailed(w, cfg, acct, contacts.Remove(ctx, hc, acct.DAVURL, acct.Name, c.Href, s.ws.Contacts)) {
		return
	}
	writeJSON(w, 200, map[string]string{"deleted": "ok"})
}
