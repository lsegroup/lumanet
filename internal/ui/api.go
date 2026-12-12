// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-vcard"

	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/calendar"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/contacts"
	mailstore "lse.group/lumanet/internal/mail/store"
	"lse.group/lumanet/internal/plugin"
	"lse.group/lumanet/internal/version"
)

const defaultTheme = "lumanet-light"

type themeInfo struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Base    string            `json:"base"`
	Builtin bool              `json:"builtin"`
	Colors  map[string]string `json:"colors"` // a few colors for the preview in Settings
}

func (s *Server) loadThemes() (map[string]*plugin.Theme, []themeInfo) {
	plugins, _ := plugin.Discover(s.ws.Layout.PluginsDir())
	themes, _ := plugin.Themes(plugins)
	var infos []themeInfo
	for _, p := range plugins {
		if t, ok := themes[p.ID]; ok {
			infos = append(infos, themeInfo{ID: p.ID, Name: t.Name, Base: t.Base, Builtin: p.Builtin, Colors: map[string]string{
				"background": t.Colors["background"], "surface": t.Colors["surface"], "text": t.Colors["text"],
				"accent": t.Colors["accent"], "selection": t.Colors["selection"],
			}})
		}
	}
	return themes, infos
}

func activeTheme(cfg *config.File, themes map[string]*plugin.Theme) string {
	if _, ok := themes[cfg.Theme]; ok {
		return cfg.Theme
	}
	return defaultTheme
}

func (s *Server) handleThemeCSS(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	themes, _ := s.loadThemes()
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Write([]byte(themes[activeTheme(cfg, themes)].CSS()))
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	type account struct {
		Name             string             `json:"name"`
		Email            string             `json:"email"`
		DisplayName      string             `json:"displayName"`
		Username         string             `json:"username"`
		Host             string             `json:"host"`
		Port             int                `json:"port"`
		DAVURL           string             `json:"davUrl"`
		SMTPHost         string             `json:"smtpHost"`
		SMTPPort         int                `json:"smtpPort"`
		Blocked          bool               `json:"blocked"`
		DAV              bool               `json:"dav"`
		Signatures       []config.Signature `json:"signatures"`
		DefaultSignature string             `json:"defaultSignature"`
	}
	type folder struct {
		Account string `json:"account"`
		Name    string `json:"name"`
		Path    string `json:"path"`
		Total   int    `json:"total"`
		Unread  int    `json:"unread"`
		Special string `json:"special"`
		Role    string `json:"role"` // "trash" or "junk" for the folders that can be emptied; found by flag or by name
	}
	st := struct {
		Prefs     map[string]string   `json:"prefs"`
		DataDir   string              `json:"dataDir"`
		Pending   int                 `json:"pending"`
		Version   map[string]string   `json:"version"`
		Demo      bool                `json:"demo"`
		Accounts  []account           `json:"accounts"`
		Folders   []folder            `json:"folders"`
		Themes    []themeInfo         `json:"themes"`
		Theme     string              `json:"theme"`
		Calendars []map[string]string `json:"calendars"`
		Books     []map[string]string `json:"books"`
	}{
		Version: map[string]string{
			"name": version.Name, "version": version.Version, "tagline": version.Tagline,
			"copyright": version.Copyright, "url": version.URL, "license": version.License,
		},
		Demo:      s.demo,
		DataDir:   s.ws.Layout.Root,
		Accounts:  []account{},
		Folders:   []folder{},
		Calendars: []map[string]string{},
		Books:     []map[string]string{},
	}
	for _, a := range cfg.Accounts {
		st.Accounts = append(st.Accounts, account{a.Name, a.Email, a.DisplayName, a.Username, a.Host, a.Port, a.DAVURL, a.SMTPHost, a.SMTPPort, a.AuthBlocked, a.DAVURL != "", nonNilSigs(a.Signatures), a.DefaultSignature})
	}
	folders, err := s.ws.Mail.Folders()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	trashOf, junkOf := map[string]string{}, map[string]string{}
	for _, f := range folders {
		if _, ok := trashOf[f.Account]; !ok {
			trashOf[f.Account], junkOf[f.Account] = s.ws.Mail.SpecialFolder(f.Account, "trash"), s.ws.Mail.SpecialFolder(f.Account, "junk")
		}
		role := ""
		switch f.Name {
		case trashOf[f.Account]:
			role = "trash"
		case junkOf[f.Account]:
			role = "junk"
		}
		st.Folders = append(st.Folders, folder{f.Account, f.Name, f.Path, f.Total, f.Unread, f.Special, role})
	}
	cols, _ := s.ws.Calendar.Collections("")
	for _, c := range cols {
		st.Calendars = append(st.Calendars, map[string]string{"account": c.Account, "name": displayName(c.Name), "href": c.Href, "color": c.Color})
	}
	books, _ := s.ws.Contacts.Books("")
	for _, b := range books {
		st.Books = append(st.Books, map[string]string{"account": b.Account, "name": b.Name, "href": b.Href})
	}
	for _, a := range cfg.Accounts {
		n, _ := s.ws.Mail.PendingChanges(a.Name)
		st.Pending += n
	}
	st.Prefs = cfg.Prefs
	if st.Prefs == nil {
		st.Prefs = map[string]string{}
	}
	themes, infos := s.loadThemes()
	st.Themes, st.Theme = infos, activeTheme(cfg, themes)
	writeJSON(w, 200, st)
}

func intParam(r *http.Request, name string, def, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil || n < 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	q := mailstore.ParseQuery(r.URL.Query().Get("q"))
	if a := r.URL.Query().Get("account"); a != "" && q.Account == "" {
		q.Account = a
	}
	q.FolderName = r.URL.Query().Get("folder")
	limit := intParam(r, "limit", 100, 500)
	q.Limit, q.Offset = limit+1, intParam(r, "offset", 0, 1<<30)
	q.Sort, q.Asc = r.URL.Query().Get("sort"), r.URL.Query().Get("dir") == "asc"

	msgs, err := s.ws.Mail.Search(q)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	more := len(msgs) > limit
	if more {
		msgs = msgs[:limit]
	}
	type item struct {
		ID        int64  `json:"id"`
		Account   string `json:"account"`
		Folder    string `json:"folder"`
		From      string `json:"from"`
		FromAddr  string `json:"fromAddr"`
		Subject   string `json:"subject"`
		Date      string `json:"date"`
		Unread    bool   `json:"unread"`
		Flagged   bool   `json:"flagged"`
		Size      int64  `json:"size"`
		To        string `json:"to"`
		HasAttach bool   `json:"hasAttach"`
	}
	out := make([]item, 0, len(msgs))
	for _, m := range msgs {
		from := m.FromName
		if from == "" {
			from = m.FromAddr
		}
		out = append(out, item{m.ID, m.Account, m.Folder, from, m.FromAddr, m.Subject, m.Date.Format(time.RFC3339),
			!strings.Contains(m.Flags, `\Seen`), strings.Contains(m.Flags, `\Flagged`), m.Size, firstAddresses(m.To, 2), m.HasAttach == 1})
	}
	writeJSON(w, 200, map[string]any{"messages": out, "more": more})
}

func (s *Server) handleMessage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, 400, "bad id")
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
	s.annotateInvites(body, m.Account)
	resp := struct {
		*Body
		ID       int64  `json:"id"`
		Account  string `json:"account"`
		Folder   string `json:"folder"`
		Frame    string `json:"frame"`
		FrameURL string `json:"frameUrl"`
		Images   string `json:"images"`
		Remote   []struct {
			Domain  string `json:"domain"`
			Trusted bool   `json:"trusted"`
		} `json:"remote"`
		SenderTrusted bool `json:"senderTrusted"`
	}{Body: body, ID: id, Account: m.Account, Folder: m.Folder, Images: imagesBlocked}
	cfg, _ := config.Load()
	var trusted []string
	if cfg != nil {
		trusted = append(trustedDomains(cfg.Prefs), ownDomains(cfg.Accounts)...)
	}
	for _, d := range body.RemoteDomains {
		resp.Remote = append(resp.Remote, struct {
			Domain  string `json:"domain"`
			Trusted bool   `json:"trusted"`
		}{d, domainTrusted(d, trusted)})
	}
	resp.SenderTrusted = body.FromDomain != "" && domainTrusted(body.FromDomain, trusted)
	if body.HTML != "" {
		csp, state := imageSources(r.URL.Query().Get("images"), body.RemoteDomains, trusted, body.FromDomain)
		resp.Images = state
		resp.Frame = FrameDocumentImages(body.HTML, csp)
		resp.FrameURL = fmt.Sprintf("/api/messages/%d/frame", id)
		if mode := r.URL.Query().Get("images"); mode == "all" || mode == "none" {
			resp.FrameURL += "?images=" + mode
		}
	}
	writeJSON(w, 200, resp)
}

func parseDay(v string, def time.Time) time.Time {
	if t, err := time.ParseInLocation("2006-01-02", v, time.Local); err == nil {
		return t
	}
	return def
}

func (s *Server) handleCalendar(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local)
	from := parseDay(r.URL.Query().Get("from"), monthStart)
	to := parseDay(r.URL.Query().Get("to"), from.AddDate(0, 1, 0))
	if to.Sub(from) > 400*24*time.Hour {
		fail(w, 400, "range too large")
		return
	}
	events, err := s.ws.Calendar.Candidates("", from, to)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	occ, _ := calendar.Agenda(events, from, to)
	occ = dedupeOccurrences(occ)
	cols, _ := s.ws.Calendar.Collections("")
	names, colors := map[string]string{}, map[string]string{}
	for _, c := range cols {
		names[c.Account+c.Href], colors[c.Account+c.Href] = displayName(c.Name), c.Color
	}
	recurring := map[string]bool{}
	for _, e := range events {
		recurring[e.Account+e.Href] = e.Recurring
	}
	type item struct {
		Href         string `json:"href"`
		CalendarHref string `json:"calendarHref"`
		Recurring    bool   `json:"recurring"`
		Account      string `json:"account"`
		Calendar     string `json:"calendar"`
		Color        string `json:"color"`
		Summary      string `json:"summary"`
		Location     string `json:"location"`
		Start        string `json:"start"`
		End          string `json:"end"`
		AllDay       bool   `json:"allDay"`
	}
	out := make([]item, 0, len(occ))
	for _, o := range occ {
		k := o.Account + o.Calendar
		out = append(out, item{o.Href, o.Calendar, recurring[o.Account+o.Href], o.Account, names[k], colors[k], o.Summary, o.Location,
			o.Start.Format(time.RFC3339), o.End.Format(time.RFC3339), o.AllDay})
	}
	writeJSON(w, 200, map[string]any{"events": out})
}

func (s *Server) handleContacts(w http.ResponseWriter, r *http.Request) {
	q := contacts.Query{
		Account: r.URL.Query().Get("account"), Book: r.URL.Query().Get("book"),
		Text: r.URL.Query().Get("q"), Limit: intParam(r, "limit", 500, 2000),
	}
	res, err := s.ws.Contacts.Search(q)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	type item struct {
		ID      int64    `json:"id"`
		Account string   `json:"account"`
		Book    string   `json:"book"`
		Name    string   `json:"name"`
		Org     string   `json:"org"`
		Emails  []string `json:"emails"`
		Phones  []string `json:"phones"`
	}
	out := make([]item, 0, len(res))
	for _, c := range res {
		out = append(out, item{c.ID, c.Account, c.Book, c.Name, c.Org, strings.Fields(c.Emails), splitPhones(c.Phones)})
	}
	writeJSON(w, 200, map[string]any{"contacts": out})
}

func splitPhones(s string) []string {
	if strings.TrimSpace(s) == "" {
		return []string{}
	}
	return strings.Split(s, ", ")
}

func (s *Server) handleContact(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, 400, "bad id")
		return
	}
	c, err := s.ws.Contacts.Get(id)
	if err != nil {
		fail(w, 404, "no such contact")
		return
	}
	card, err := vcard.NewDecoder(strings.NewReader(c.Raw)).Decode()
	if err != nil {
		fail(w, 500, "unreadable vCard")
		return
	}
	type labeled struct {
		Value string `json:"value"`
		Type  string `json:"type"`
	}
	list := func(field string) []labeled {
		out := []labeled{}
		for _, f := range card[field] {
			out = append(out, labeled{f.Value, strings.ToLower(strings.Join(f.Params.Types(), ", "))})
		}
		return out
	}
	addrs := []string{}
	for _, a := range card.Addresses() {
		var parts []string
		for _, p := range []string{a.StreetAddress, a.ExtendedAddress, a.PostalCode + " " + a.Locality, a.Region, a.Country} {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
		addrs = append(addrs, strings.Join(parts, ", "))
	}
	writeJSON(w, 200, map[string]any{
		"id": c.ID, "account": c.Account, "name": c.Name,
		"org":   strings.ReplaceAll(card.PreferredValue(vcard.FieldOrganization), ";", " "),
		"title": card.PreferredValue(vcard.FieldTitle), "note": card.PreferredValue(vcard.FieldNote),
		"emails": list(vcard.FieldEmail), "phones": list(vcard.FieldTelephone), "urls": list(vcard.FieldURL),
		"addresses": addrs,
	})
}

func (s *Server) logJob(format string, a ...any) {
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	s.jobLog = append(s.jobLog, fmt.Sprintf(format, a...))
	if len(s.jobLog) > 200 {
		s.jobLog = s.jobLog[len(s.jobLog)-200:]
	}
}

func (s *Server) startJob(name string, fn func(logf func(string, ...any))) bool {
	s.jobMu.Lock()
	if s.job != "" {
		s.jobMu.Unlock()
		return false
	}
	s.job, s.jobLog = name, nil
	s.jobMu.Unlock()
	go func() {
		fn(s.logJob)
		s.jobMu.Lock()
		s.job = ""
		s.jobLog = append(s.jobLog, "finished")
		s.jobMu.Unlock()
	}()
	return true
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	log := s.jobLog
	if log == nil {
		log = []string{}
	}
	writeJSON(w, 200, map[string]any{"running": s.job, "log": log})
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	if s.demo {
		fail(w, 400, "Demo mode: no real accounts to sync.")
		return
	}
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	only := r.URL.Query().Get("account")
	if only != "" && cfg.Find(only) == nil {
		fail(w, 404, "No such account.")
		return
	}
	if !s.startJob("sync", func(logf func(string, ...any)) {
		s.ws.SyncAccounts(context.Background(), cfg, only, app.Everything, logf)
	}) {
		fail(w, 409, "Another job is running.")
		return
	}
	writeJSON(w, 202, map[string]string{"started": "sync"})
}

func (s *Server) handleReindex(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if !s.startJob("reindex", func(logf func(string, ...any)) {
		for _, a := range cfg.Accounts {
			if err := s.ws.Reindex(a, app.Everything, logf); err != nil {
				logf("%s: error: %v", a.Name, err)
			}
		}
	}) {
		fail(w, 409, "Another job is running.")
		return
	}
	writeJSON(w, 202, map[string]string{"started": "reindex"})
}

func (s *Server) handleTheme(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		fail(w, 400, "bad request")
		return
	}
	themes, _ := s.loadThemes()
	if _, ok := themes[in.ID]; !ok {
		fail(w, 404, "no such theme")
		return
	}
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	cfg.Theme = in.ID
	if err := cfg.Save(); err != nil {
		fail(w, 500, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleQuit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 202, map[string]string{"status": "bye"})
	s.Quit()
}

// handleFlags marks a message read/unread or starred. The change shows at
// once and reaches the server at the next sync.
func (s *Server) handleFlags(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, 400, "bad id")
		return
	}
	var in struct {
		Seen    *bool `json:"seen"`
		Flagged *bool `json:"flagged"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || (in.Seen == nil && in.Flagged == nil) {
		fail(w, 400, "bad request")
		return
	}
	for flag, on := range map[string]*bool{`\Seen`: in.Seen, `\Flagged`: in.Flagged} {
		if on == nil {
			continue
		}
		if _, err := s.ws.Mail.SetFlag(id, flag, *on); err != nil {
			fail(w, 404, "no such message")
			return
		}
	}
	m, err := s.ws.Mail.Get(id)
	if err != nil {
		fail(w, 404, "no such message")
		return
	}
	writeJSON(w, 200, map[string]any{"unread": !strings.Contains(m.Flags, `\Seen`), "flagged": strings.Contains(m.Flags, `\Flagged`)})
}

// handleAttachment sends one attachment as a forced download. It is never
// shown inside the application: the type is neutral, the browser may not
// sniff it, and a sandbox policy applies even if a browser tried to render it.
func (s *Server) handleAttachment(w http.ResponseWriter, r *http.Request) {
	id, err1 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n, err2 := strconv.Atoi(r.PathValue("n"))
	if err1 != nil || err2 != nil || n < 0 {
		fail(w, 400, "bad request")
		return
	}
	raw, err := s.ws.ReadMessage(id)
	if err != nil {
		fail(w, 404, "no such message")
		return
	}
	b, err := RenderMessage(raw)
	if err != nil || n >= len(b.Attachments) {
		fail(w, 404, "no such attachment")
		return
	}
	a := b.Attachments[n]
	name := SafeFilename(a.Name)
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(name, `\`, "_")+`"; filename*=UTF-8''`+url.PathEscape(name))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Content-Length", strconv.Itoa(len(a.Data)))
	w.Write(a.Data)
}

// handleMove deletes (to Trash) or archives a message. The message disappears
// at once; the server is told at the next sync.
func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, 400, "bad id")
		return
	}
	var in struct {
		To           string `json:"to"`
		ConfirmPurge bool   `json:"confirmPurge"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		fail(w, 400, "bad request")
		return
	}
	m, err := s.ws.Mail.Get(id)
	if err != nil {
		fail(w, 404, "no such message")
		return
	}
	action, dest, err := s.ws.Mail.QueueMove(id, in.To, in.ConfirmPurge)
	switch {
	case errors.Is(err, mailstore.ErrNeedConfirm):
		writeJSON(w, 409, map[string]any{"error": err.Error(), "needsConfirm": true})
		return
	case errors.Is(err, mailstore.ErrNoSpecialFolder), errors.Is(err, mailstore.ErrAlreadyThere):
		fail(w, 409, err.Error())
		return
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "no such message")
		return
	case err != nil:
		fail(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"action": action, "dest": dest, "account": m.Account})
}

// handleAddresses suggests recipients while typing: address book first, then
// people who wrote to you, without the user's own addresses.
func (s *Server) handleAddresses(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	type item struct {
		Name   string `json:"name"`
		Email  string `json:"email"`
		Source string `json:"source"`
	}
	out := []item{}
	if len([]rune(q)) < 2 {
		writeJSON(w, 200, map[string]any{"suggestions": out})
		return
	}
	own := map[string]bool{}
	if cfg, err := config.Load(); err == nil {
		for _, a := range cfg.Accounts {
			own[strings.ToLower(a.Email)] = true
		}
	}
	seen := map[string]bool{}
	add := func(name, email, source string) {
		k := strings.ToLower(strings.TrimSpace(email))
		if k == "" || own[k] || seen[k] || len(out) >= 8 {
			return
		}
		seen[k] = true
		out = append(out, item{Name: name, Email: strings.TrimSpace(email), Source: source})
	}
	if contacts, err := s.ws.Contacts.Search(contacts.Query{Text: q, Limit: 20}); err == nil {
		for _, c := range contacts {
			for _, e := range strings.Fields(c.Emails) {
				add(c.Name, e, "contact")
			}
		}
	}
	if people, err := s.ws.Mail.Correspondents(q, 20); err == nil {
		for _, p := range people {
			add(p.Name, p.Addr, "mail")
		}
	}
	writeJSON(w, 200, map[string]any{"suggestions": out})
}

// firstAddresses returns the first n email addresses from the stored recipient
// text (addresses and names, lowercase, space separated).
func firstAddresses(to string, n int) string {
	var out []string
	for _, f := range strings.Fields(to) {
		if strings.Contains(f, "@") {
			out = append(out, f)
			if len(out) == n {
				break
			}
		}
	}
	return strings.Join(out, ", ")
}

// prefKeys are the interface settings the browser may store.
var prefKeys = map[string]bool{
	"layout": true, "folderW": true, "listW": true, "listH": true, "view": true, "calMode": true,
	"autoSyncMin": true, "markRead": true, "columns": true, "sort": true, trustPref: true,
	"timezone": true, "officeStart": true, "officeEnd": true, "officeDays": true, "calHours": true,
}

// prefMu keeps two quick preference saves from reading and writing the config at once.
var prefMu sync.Mutex

func (s *Server) handlePref(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil || !prefKeys[in.Key] || len(in.Value) > 8192 {
		fail(w, 400, "bad request")
		return
	}
	prefMu.Lock()
	defer prefMu.Unlock()
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if cfg.Prefs == nil {
		cfg.Prefs = map[string]string{}
	}
	cfg.Prefs[in.Key] = in.Value
	if err := cfg.Save(); err != nil {
		fail(w, 500, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleBulk applies one action to many messages: trash, archive, junk (spam
// or not spam), read, unread, star, unstar.
func (s *Server) handleBulk(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs          []int64 `json:"ids"`
		Action       string  `json:"action"`
		ConfirmPurge bool    `json:"confirmPurge"`
		Dest         string  `json:"dest"` // target folder for move and copy
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil || len(in.IDs) == 0 || len(in.IDs) > 2000 {
		fail(w, 400, "bad request")
		return
	}
	move := map[string]bool{"trash": true, "archive": true, "junk": true}
	flag := map[string]struct {
		flag string
		on   bool
	}{"read": {`\Seen`, true}, "unread": {`\Seen`, false}, "star": {`\Flagged`, true}, "unstar": {`\Flagged`, false}}
	transfer := in.Action == "move" || in.Action == "copy"
	if !move[in.Action] && !transfer && flag[in.Action].flag == "" {
		fail(w, 400, "unknown action")
		return
	}
	if transfer && strings.TrimSpace(in.Dest) == "" {
		fail(w, 400, "choose a folder")
		return
	}
	seen := map[int64]bool{}
	var ids []int64
	for _, id := range in.IDs {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}

	if in.Action == "trash" && !in.ConfirmPurge { // refuse before changing anything
		purge := 0
		for _, id := range ids {
			if m, err := s.ws.Mail.Get(id); err == nil && s.ws.Mail.SpecialFolder(m.Account, "trash") == m.Folder {
				purge++
			}
		}
		if purge > 0 {
			writeJSON(w, 409, map[string]any{"error": fmt.Sprintf("%d of these messages are already in the Trash; deleting them again removes them permanently.", purge), "needsConfirm": true, "purge": purge})
			return
		}
	}

	type failure struct {
		ID    int64  `json:"id"`
		Error string `json:"error"`
	}
	failed := []failure{}
	accounts := map[string]bool{}
	done := 0
	for _, id := range ids {
		m, err := s.ws.Mail.Get(id)
		if err != nil {
			failed = append(failed, failure{id, "no such message"})
			continue
		}
		if transfer {
			err = s.ws.Mail.QueueTransfer(id, in.Action, in.Dest)
		} else if move[in.Action] {
			_, _, err = s.ws.Mail.QueueMove(id, in.Action, in.ConfirmPurge)
		} else {
			_, err = s.ws.Mail.SetFlag(id, flag[in.Action].flag, flag[in.Action].on)
		}
		if err != nil {
			failed = append(failed, failure{id, err.Error()})
			continue
		}
		accounts[m.Account] = true
		done++
	}
	names := []string{}
	for a := range accounts {
		names = append(names, a)
	}
	writeJSON(w, 200, map[string]any{"done": done, "failed": failed, "accounts": names})
}

// displayName shows "Calendar" for a calendar whose server-side name is the path "user@host/Calendar".
func displayName(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 && i < len(name)-1 {
		return name[i+1:]
	}
	return name
}

func nonNilSigs(l []config.Signature) []config.Signature {
	if l == nil {
		return []config.Signature{}
	}
	return l
}

// handleEmptyFolder removes every message of the Trash or Junk folder for good (at the next sync, on the server).
// No other folder can be emptied this way.
func (s *Server) handleEmptyFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Account string `json:"account"`
		Folder  string `json:"folder"`
		Confirm bool   `json:"confirm"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || in.Account == "" || in.Folder == "" || !in.Confirm {
		fail(w, 400, "bad request")
		return
	}
	trash, junk := s.ws.Mail.SpecialFolder(in.Account, "trash"), s.ws.Mail.SpecialFolder(in.Account, "junk")
	if in.Folder != trash && in.Folder != junk {
		fail(w, 409, "Only the Trash and Junk folders can be emptied.")
		return
	}
	n, err := s.ws.Mail.EmptyFolder(in.Account, in.Folder)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"purged": n, "accounts": []string{in.Account}})
}
