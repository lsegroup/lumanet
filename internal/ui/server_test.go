// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/demo"
)

type harness struct {
	t      *testing.T
	srv    *Server
	ts     *httptest.Server
	client *http.Client
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	t.Setenv("LUMANET_HOME", t.TempDir())
	ws, err := app.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	if err := demo.Seed(ws.Layout, ws); err != nil {
		t.Fatal(err)
	}
	srv := New(ws, true)
	ts := httptest.NewUnstartedServer(nil)
	srv.host = ts.Listener.Addr().String()
	_, srv.port, _ = strings.Cut(srv.host, ":")
	ts.Config.Handler = srv.Handler()
	ts.Start()
	t.Cleanup(ts.Close)

	jar, _ := cookiejar.New(nil)
	return &harness{t: t, srv: srv, ts: ts, client: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (h *harness) login() {
	h.t.Helper()
	resp, err := h.client.Get(h.srv.URL(h.ts.Listener))
	if err != nil {
		h.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		h.t.Fatalf("login link: want 303, got %d", resp.StatusCode)
	}
}

func (h *harness) get(path string, out any) int {
	h.t.Helper()
	resp, err := h.client.Get(h.ts.URL + path)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode == 200 {
		if err := json.Unmarshal(body, out); err != nil {
			h.t.Fatalf("%s: bad JSON: %v\n%s", path, err, body)
		}
	}
	return resp.StatusCode
}

func (h *harness) post(path, body string, headers map[string]string) int {
	h.t.Helper()
	req, _ := http.NewRequest("POST", h.ts.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

var lumanetHeader = map[string]string{"X-Requested-With": "lumanet"}

func TestAccessControl(t *testing.T) {
	h := newHarness(t)

	if code := h.get("/api/state", nil); code != 403 {
		t.Fatalf("no cookie must be forbidden, got %d", code)
	}
	req, _ := http.NewRequest("GET", h.srv.URL(h.ts.Listener), nil)
	req.Host = "evil.example"
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 403 {
		t.Fatalf("foreign Host header (DNS rebinding) must be forbidden: %v %v", resp, err)
	}

	link := h.srv.URL(h.ts.Listener)
	h.login()
	if code := h.get("/api/state", nil); code != 200 {
		t.Fatalf("after login: %d", code)
	}
	other := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := other.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("the login link must work only once, second use got %d", resp.StatusCode)
	}

	if code := h.post("/api/theme", `{"id":"lumanet-dark"}`, nil); code != 403 {
		t.Fatalf("POST without X-Requested-With must be forbidden, got %d", code)
	}
	if code := h.post("/api/theme", `{"id":"lumanet-dark"}`, map[string]string{"X-Requested-With": "lumanet", "Origin": "http://evil.example"}); code != 403 {
		t.Fatalf("POST from a foreign Origin must be forbidden, got %d", code)
	}
	if code := h.post("/api/theme", `{"id":"nope"}`, lumanetHeader); code != 404 {
		t.Fatalf("unknown theme: %d", code)
	}
}

func TestStaticAssetsAndLogo(t *testing.T) {
	h := newHarness(t)
	h.login()
	resp, err := h.client.Get(h.ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	for _, want := range []string{`id="brand"`, `width="16" height="16"`, `data-view="mail"`, `data-view="calendar"`, `data-view="contacts"`, `id="menubar-right"`, `id="dlg-about"`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	// Order in the header: logo, mail, calendar, address book, menus, Help on the right.
	order := []string{`id="brand"`, `data-view="mail"`, `data-view="calendar"`, `data-view="contacts"`, `id="menubar"`, `id="menubar-right"`}
	last := -1
	for _, m := range order {
		i := strings.Index(string(page), m)
		if i <= last {
			t.Errorf("header order wrong at %s", m)
		}
		last = i
	}

	for path, size := range map[string]int{"/brand/lse-logo-16.png": 16} {
		resp, err := h.client.Get(h.ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := png.DecodeConfig(resp.Body)
		resp.Body.Close()
		if err != nil || cfg.Width != size || cfg.Height != size {
			t.Errorf("%s: %v %+v", path, err, cfg)
		}
	}
	for _, p := range []string{"/app.js", "/app.css", "/theme.css"} {
		if code := h.get(p, nil); code != 200 {
			t.Errorf("%s: %d", p, code)
		}
	}
}

func TestAPI(t *testing.T) {
	h := newHarness(t)
	h.login()

	var st struct {
		DataDir  string
		Version  map[string]string
		Demo     bool
		Accounts []struct{ Name, Email string }
		Folders  []struct {
			Account, Name, Path string
			Total, Unread       int
		}
		Themes []themeInfo
		Theme  string
	}
	if h.get("/api/state", &st) != 200 {
		t.Fatal("state")
	}
	if st.Version["version"] != "0.1.0" || st.Version["url"] != "https://lumanet.info" || !strings.Contains(st.Version["copyright"], "LSE Group") {
		t.Fatalf("about info: %v", st.Version)
	}
	if st.DataDir == "" || !strings.Contains(st.DataDir, "/") {
		t.Fatalf("the data folder must be reported for the Settings page: %q", st.DataDir)
	}
	for _, th := range st.Themes {
		if th.Colors["background"] == "" || th.Colors["accent"] == "" {
			t.Fatalf("themes need preview colors: %+v", th)
		}
	}
	if !st.Demo || len(st.Accounts) != 2 || len(st.Themes) != 2 || st.Theme != "lumanet-light" {
		t.Fatalf("state: %+v", st)
	}
	foundArchive := false
	for _, f := range st.Folders {
		if f.Path == "Archive/2026.mbox" && f.Account == "store" {
			foundArchive = true
		}
	}
	if !foundArchive {
		t.Fatalf("nested folder missing: %+v", st.Folders)
	}

	type msgList struct {
		Messages []struct {
			ID                                 int64
			Account, Folder, FromAddr, Subject string
			Unread                             bool
		}
		More bool
	}
	var all, dom msgList
	h.get("/api/messages?limit=500", &all)
	h.get("/api/messages?q="+url.QueryEscape("domain:northwind.example"), &dom)
	if len(all.Messages) != 16 {
		t.Fatalf("all mail across both accounts: want 16, got %d", len(all.Messages))
	}
	if len(dom.Messages) != 6 {
		t.Fatalf("domain:northwind.example must match the domain and its subdomains across folders: got %d", len(dom.Messages))
	}
	for _, m := range dom.Messages {
		if !strings.HasSuffix(m.FromAddr, "northwind.example") && !strings.Contains(m.Folder, "Sent") {
			t.Errorf("unexpected sender %s", m.FromAddr)
		}
	}
	var inbox msgList
	h.get("/api/messages?account=store&folder=INBOX&limit=3", &inbox)
	if len(inbox.Messages) != 3 || !inbox.More {
		t.Fatalf("paging: %+v", inbox)
	}

	var newsletter struct {
		Subject, HTML, Frame string
		RemoteContent        bool
		Account, Folder      string
	}
	var found *struct{ ID int64 }
	var hits msgList
	h.get("/api/messages?q=Weekly", &hits)
	if len(hits.Messages) == 0 {
		t.Fatal("full-text search for the newsletter failed")
	}
	found = &struct{ ID int64 }{hits.Messages[0].ID}
	if h.get("/api/messages/"+itoa(int(found.ID)), &newsletter) != 200 {
		t.Fatal("message detail")
	}
	if !newsletter.RemoteContent || !strings.Contains(newsletter.Frame, "data:image/png;base64,") ||
		!strings.Contains(newsletter.Frame, "default-src 'none'") {
		t.Fatalf("html message not prepared safely: remote=%v frame=%.200s", newsletter.RemoteContent, newsletter.Frame)
	}

	var german struct{ Text, Subject string }
	var de msgList
	h.get("/api/messages?q="+url.QueryEscape("from:jonas"), &de)
	h.get("/api/messages/"+itoa(int(de.Messages[0].ID)), &german)
	if german.Subject != "Grüße aus München" || !strings.Contains(german.Text, "Schöne Grüße") {
		t.Fatalf("non-ASCII mail: %+v", german)
	}

	now := time.Now()
	var cal struct {
		Events []struct {
			Summary, Calendar, Color string
			AllDay                   bool
		}
	}
	h.get("/api/calendar?from="+now.Format("2006-01-02")+"&to="+now.AddDate(0, 0, 7).Format("2006-01-02"), &cal)
	counts := map[string]int{}
	for _, e := range cal.Events {
		counts[e.Summary]++
	}
	if counts["Board meeting"] != 1 || counts["Supplier contract call"] != 1 || counts["Dentist"] != 1 || counts["Team standup"] < 3 {
		t.Fatalf("calendar week: %v", counts)
	}
	for _, e := range cal.Events {
		if e.Summary == "Board meeting" && (e.Calendar != "Work" || e.Color != "#2a68de") {
			t.Fatalf("calendar name/color: %+v", e)
		}
		if e.Summary == "Dentist" && !e.AllDay {
			t.Fatal("dentist must be all-day")
		}
	}
	if code := h.get("/api/calendar?from=2020-01-01&to=2026-12-31", nil); code != 400 {
		t.Fatalf("huge range must be refused, got %d", code)
	}

	var people struct {
		Contacts []struct {
			ID     int64
			Name   string
			Emails []string
		}
	}
	h.get("/api/contacts?q=northwind", &people)
	if len(people.Contacts) != 2 {
		t.Fatalf("contacts search: %+v", people)
	}
	var card struct {
		Name, Org, Title string
		Emails, Phones   []struct{ Value, Type string }
		Addresses        []string
	}
	var alex int64
	for _, c := range people.Contacts {
		if c.Name == "Alex Morgan" {
			alex = c.ID
		}
	}
	h.get("/api/contacts/"+itoa(int(alex)), &card)
	if card.Title != "Head of Procurement" || len(card.Emails) != 1 || card.Emails[0].Value != "alex@northwind.example" ||
		card.Emails[0].Type != "work" || len(card.Phones) != 1 || len(card.Addresses) != 1 {
		t.Fatalf("contact card: %+v", card)
	}

	if code := h.post("/api/sync", "", lumanetHeader); code != 400 {
		t.Fatalf("sync in demo mode must be refused, got %d", code)
	}
	if code := h.post("/api/theme", `{"id":"lumanet-dark"}`, lumanetHeader); code != 204 {
		t.Fatalf("theme switch: %d", code)
	}
	resp, _ := h.client.Get(h.ts.URL + "/theme.css")
	css, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Contains(css, []byte("color-scheme: dark")) {
		t.Fatalf("theme.css after switch:\n%s", css)
	}
	if code := h.post("/api/reindex", "", lumanetHeader); code != 202 {
		t.Fatalf("reindex: %d", code)
	}
	for i := 0; i < 50; i++ {
		var j struct {
			Running string
			Log     []string
		}
		h.get("/api/job", &j)
		if j.Running == "" {
			if len(j.Log) == 0 || j.Log[len(j.Log)-1] != "finished" {
				t.Fatalf("job log: %v", j.Log)
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	var again msgList
	h.get("/api/messages?limit=500", &again)
	if len(again.Messages) != 16 {
		t.Fatalf("after reindex: %d messages", len(again.Messages))
	}
}

func TestFlagsEndpoint(t *testing.T) {
	h := newHarness(t)
	h.login()
	type list struct {
		Messages []struct {
			ID      int64
			Unread  bool
			Flagged bool
		}
	}
	var l list
	h.get("/api/messages?q="+url.QueryEscape("subject:Q4"), &l)
	id := l.Messages[0].ID
	if !l.Messages[0].Unread {
		t.Fatal("demo message must start unread")
	}
	unreadTotal := func() int {
		var st struct{ Folders []struct{ Unread int } }
		h.get("/api/state", &st)
		n := 0
		for _, f := range st.Folders {
			n += f.Unread
		}
		return n
	}
	before := unreadTotal()

	var r struct{ Unread, Flagged bool }
	path := "/api/messages/" + itoa(int(id)) + "/flags"
	if code := h.postJSON(path, `{"seen":true}`, &r); code != 200 || r.Unread {
		t.Fatalf("mark read: %d %+v", code, r)
	}
	if after := unreadTotal(); after != before-1 {
		t.Fatalf("folder unread counts must follow: %d -> %d", before, after)
	}
	if code := h.postJSON(path, `{"flagged":true}`, &r); code != 200 || !r.Flagged || r.Unread {
		t.Fatalf("star: %d %+v", code, r)
	}
	if code := h.postJSON(path, `{"seen":false,"flagged":false}`, &r); code != 200 || !r.Unread || r.Flagged {
		t.Fatalf("unread + unstar: %d %+v", code, r)
	}
	if code := h.postJSON(path, `{}`, nil); code != 400 {
		t.Fatalf("empty body: %d", code)
	}
	if code := h.postJSON("/api/messages/999999/flags", `{"seen":true}`, nil); code != 404 {
		t.Fatalf("unknown message: %d", code)
	}
	if ops, _ := h.srv.ws.Mail.PendingFlags("store", "INBOX"); len(ops) != 0 {
		// read, star, then unread+unstar: the net change on the server is nothing
		for _, o := range ops {
			if o.Add {
				t.Fatalf("no flag should remain to be ADDED on the server: %+v", ops)
			}
		}
	}
}

func (h *harness) postJSON(path, body string, out any) int {
	h.t.Helper()
	req, _ := http.NewRequest("POST", h.ts.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "lumanet")
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func TestDeleteArchivePurgeEndpoint(t *testing.T) {
	h := newHarness(t)
	h.login()
	type list struct {
		Messages []struct {
			ID      int64
			Subject string
		}
	}
	find := func(q string) int64 {
		var l list
		h.get("/api/messages?q="+url.QueryEscape(q), &l)
		if len(l.Messages) == 0 {
			t.Fatalf("no message for %q", q)
		}
		return l.Messages[0].ID
	}
	count := func() int {
		var l list
		h.get("/api/messages?limit=500", &l)
		return len(l.Messages)
	}
	var res map[string]string
	var errRes map[string]any

	lunch := find("subject:Lunch")
	before := count()
	if code := h.postJSON("/api/messages/"+itoa(int(lunch))+"/move", `{"to":"trash"}`, &res); code != 200 || res["action"] != "trash" || res["dest"] != "Trash" || res["account"] != "store" {
		t.Fatalf("delete: %d %v", code, res)
	}
	if count() != before-1 {
		t.Fatalf("a deleted message must leave the list at once: %d -> %d", before, count())
	}
	var st struct {
		Pending int
		Folders []struct{ Name string }
	}
	h.get("/api/state", &st)
	if st.Pending != 1 {
		t.Fatalf("the state must report the change waiting for the server: %d", st.Pending)
	}
	if code := h.postJSON("/api/messages/"+itoa(int(lunch))+"/move", `{"to":"trash"}`, nil); code != 404 {
		t.Fatalf("a message that is already gone: %d", code)
	}

	arch := find("subject:Invoice 2026-1187")
	if code := h.postJSON("/api/messages/"+itoa(int(arch))+"/move", `{"to":"archive"}`, &res); code != 200 || res["action"] != "archive" || res["dest"] != "Archive" {
		t.Fatalf("archive: %d %v", code, res)
	}

	old := find("subject:old newsletter")
	if code := h.postJSON("/api/messages/"+itoa(int(old))+"/move", `{"to":"trash"}`, &errRes); code != 409 || errRes["needsConfirm"] != true {
		t.Fatalf("deleting from Trash must ask first: %d %v", code, errRes)
	}
	if count() != before-2 {
		t.Fatal("an unconfirmed purge must not hide the message")
	}
	if code := h.postJSON("/api/messages/"+itoa(int(old))+"/move", `{"to":"trash","confirmPurge":true}`, &res); code != 200 || res["action"] != "purge" {
		t.Fatalf("confirmed purge: %d %v", code, res)
	}
	if code := h.postJSON("/api/messages/"+itoa(int(find("subject:Q4")))+"/move", `{"to":"spam"}`, nil); code != 400 {
		t.Fatalf("unknown target: %d", code)
	}
	h.get("/api/state", &st)
	if st.Pending != 3 {
		t.Fatalf("three changes are waiting: %d", st.Pending)
	}
	// a rebuilt index must keep the pending changes hidden
	if code := h.post("/api/reindex", "", lumanetHeader); code != 202 {
		t.Fatal(code)
	}
	time.Sleep(300 * time.Millisecond)
	if count() != before-3 {
		t.Fatalf("after a reindex pending deletions must stay hidden: %d", count())
	}
}

func TestAddressSuggestions(t *testing.T) {
	h := newHarness(t)
	h.login()
	type sug struct{ Name, Email, Source string }
	get := func(q string) []sug {
		var r struct{ Suggestions []sug }
		if code := h.get("/api/addresses?q="+url.QueryEscape(q), &r); code != 200 {
			t.Fatalf("%q: %d", q, code)
		}
		return r.Suggestions
	}
	if got := get("a"); len(got) != 0 {
		t.Fatalf("one character must not search: %+v", got)
	}
	north := get("northwind")
	var contact, mail int
	emails := map[string]bool{}
	for _, s := range north {
		emails[s.Email] = true
		switch s.Source {
		case "contact":
			contact++
		case "mail":
			mail++
		}
	}
	if !emails["alex@northwind.example"] || !emails["support@northwind.example"] || !emails["billing@mail.northwind.example"] {
		t.Fatalf("expected contacts and correspondents: %+v", north)
	}
	if north[0].Source != "contact" {
		t.Fatalf("the address book comes first: %+v", north)
	}
	if contact == 0 || mail == 0 {
		t.Fatalf("both sources must contribute: %d contacts, %d from mail", contact, mail)
	}
	seen := map[string]bool{}
	for _, s := range north {
		if seen[s.Email] {
			t.Fatalf("duplicate %s", s.Email)
		}
		seen[s.Email] = true
	}
	for _, s := range get("lumanet") {
		if strings.HasSuffix(s.Email, "@lumanet.info") {
			t.Fatalf("the user's own addresses must not be suggested: %+v", s)
		}
	}
	if got := get("Müller"); len(got) == 0 || got[0].Email != "jonas@example.de" {
		t.Fatalf("name search with umlaut: %+v", got)
	}
	if got := get("100%_"); len(got) != 0 {
		t.Fatalf("LIKE wildcards must be escaped: %+v", got)
	}
}
