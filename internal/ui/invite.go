// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/calendar"
	"lse.group/lumanet/internal/config"
)

// annotateInvites adds what only this installation knows: which attendee is the user, and whether the event is
// already in one of the user's calendars.
func (s *Server) annotateInvites(b *Body, account string) {
	if len(b.Invites) == 0 {
		return
	}
	cfg, err := config.Load()
	if err != nil {
		return
	}
	own := map[string]string{} // address -> display name
	for _, a := range cfg.Accounts {
		own[strings.ToLower(a.Email)] = a.DisplayName
	}
	first := ""
	if a := cfg.Find(account); a != nil {
		first = strings.ToLower(a.Email)
	}
	for i := range b.Invites {
		inv := &b.Invites[i]
		for _, att := range inv.Attendees { // the account that received the message wins when several match
			if _, ok := own[att.Email]; ok && (inv.Me == nil || att.Email == first) {
				p := att
				if p.Name == "" {
					p.Name = own[att.Email]
				}
				inv.Me = &p
			}
		}
		if ev, _ := s.ws.Calendar.FindByUID(inv.UID); len(ev) > 0 {
			inv.Existing = &calendar.Existing{Account: ev[0].Account, Calendar: s.ws.Calendar.CollectionName(ev[0].Account, ev[0].Calendar), Href: ev[0].Href}
		}
	}
}

type inviteInput struct {
	Index    int    `json:"index"`
	Response string `json:"response"` // accepted, tentative, declined, add, remove
	Account  string `json:"account"`  // where the event is saved (accepted, tentative, add)
	Calendar string `json:"calendar"` // calendar (collection href) in that account
}

var replySubject = map[string]string{"accepted": "Accepted", "tentative": "Tentatively accepted", "declined": "Declined"}
var replyVerb = map[string]string{"accepted": "accepted", "tentative": "tentatively accepted", "declined": "declined"}

// handleInvite answers an invitation in a message: saves the event in a calendar and/or tells the organizer.
func (s *Server) handleInvite(w http.ResponseWriter, r *http.Request) {
	if s.demo {
		fail(w, 400, "Demo mode: nothing is saved or sent.")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in inviteInput
	if err != nil || json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in) != nil {
		fail(w, 400, "Bad request.")
		return
	}
	m, err := s.ws.Mail.Get(id)
	if err != nil {
		fail(w, 404, "no such message")
		return
	}
	raw, err := s.ws.ReadMessage(id)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	body, err := RenderMessage(raw)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if in.Index < 0 || in.Index >= len(body.Invites) {
		fail(w, 404, "no such invitation")
		return
	}
	s.annotateInvites(body, m.Account)
	inv := body.Invites[in.Index]
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	mailAcct := cfg.Find(m.Account)
	if mailAcct == nil {
		fail(w, 404, "No such account.")
		return
	}
	me := calendar.Person{Name: mailAcct.DisplayName, Email: strings.ToLower(mailAcct.Email)}
	if inv.Me != nil {
		me = *inv.Me
	}
	out := map[string]any{}

	switch in.Response {
	case "remove":
		if !s.removeSavedEvent(w, r, inv) {
			return
		}
		writeJSON(w, 200, map[string]any{"removed": true})
		return
	case "add", "accepted", "tentative":
		status := ""
		if in.Response != "add" {
			status, _ = calendar.StatusFor(in.Response)
		}
		if in.Account == "" || in.Calendar == "" {
			fail(w, 400, "Choose a calendar.")
			return
		}
		cal, err := inv.ForCalendar(me, status)
		if err != nil {
			fail(w, 400, "This invitation cannot be read: "+err.Error())
			return
		}
		cfg2, acct, hc, ok := s.davTarget(w, in.Account)
		if !ok {
			return
		}
		s.davMu.Lock()
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		err = calendar.Import(ctx, hc, acct.DAVURL, acct.Name, s.ws.Calendar, in.Calendar, cal, inv.UID, func(string, ...any) {})
		cancel()
		s.davMu.Unlock()
		if s.davFailed(w, cfg2, acct, err) {
			return
		}
		out["added"] = true
		if in.Response == "add" {
			writeJSON(w, 200, out)
			return
		}
	case "declined":
	default:
		fail(w, 400, "Unknown answer.")
		return
	}

	// tell the organizer (a plain file or a published event has nobody to answer to)
	if inv.Method == "REQUEST" && inv.Organizer.Email != "" && inv.Organizer.Email != me.Email && replySubject[in.Response] != "" {
		warn, ok := s.sendInviteReply(w, r, cfg, *mailAcct, inv, me, in.Response)
		if !ok {
			return
		}
		if warn != "" {
			out["warning"] = warn
		} else {
			out["replied"] = true
		}
	}
	writeJSON(w, 200, out)
}

// sendInviteReply mails the answer to the organizer. A failure after the event was already saved is returned as a
// warning (ok stays true); otherwise it answers the request itself.
func (s *Server) sendInviteReply(w http.ResponseWriter, r *http.Request, cfg *config.File, acct config.Account, inv calendar.Invite, me calendar.Person, response string) (warning string, ok bool) {
	status, _ := calendar.StatusFor(response)
	ics, err := inv.ReplyICS(me, status)
	if err != nil {
		fail(w, 500, err.Error())
		return "", false
	}
	if acct.AuthBlocked {
		fail(w, 409, "This account is blocked after a failed login. Fix its password under Settings > Accounts.")
		return "", false
	}
	if !s.sendMu.TryLock() {
		fail(w, 409, "A message is already being sent.")
		return "", false
	}
	defer s.sendMu.Unlock()
	who := me.Name
	if who == "" {
		who = me.Email
	}
	_, err = s.ws.SendMail(r.Context(), acct, app.Outgoing{
		Account: acct.Name, To: inv.Organizer.Email,
		Subject: replySubject[response] + ": " + inv.Summary,
		Body:    fmt.Sprintf("%s has %s this invitation: %s\n", who, replyVerb[response], inv.Summary),
		ICal:    ics,
	})
	switch {
	case app.IsAuthError(err):
		app.BlockAccount(cfg, acct.Name)
		fail(w, 401, "The outgoing server rejected the password. The account is now blocked so it does not get locked; fix the password under Settings > Accounts.")
		return "", false
	case err != nil:
		return "The reply to the organizer could not be sent: " + err.Error(), true
	}
	s.startJob("sync", func(logf func(string, ...any)) {
		s.ws.SyncAccounts(context.Background(), cfg, acct.Name, app.What{Mail: true}, logf)
	})
	return "", true
}

// removeSavedEvent deletes the saved copies of a cancelled event; it answers the request itself on failure.
func (s *Server) removeSavedEvent(w http.ResponseWriter, r *http.Request, inv calendar.Invite) bool {
	events, _ := s.ws.Calendar.FindByUID(inv.UID)
	if len(events) == 0 {
		fail(w, 404, "This event is not in any of your calendars.")
		return false
	}
	for _, e := range events {
		cfg, acct, hc, ok := s.davTarget(w, e.Account)
		if !ok {
			return false
		}
		s.davMu.Lock()
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		err := calendar.Remove(ctx, hc, acct.DAVURL, acct.Name, e.Href, s.ws.Calendar, func(string, ...any) {})
		cancel()
		s.davMu.Unlock()
		if s.davFailed(w, cfg, acct, err) {
			return false
		}
	}
	return true
}
