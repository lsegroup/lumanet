// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"lse.group/lumanet/branding"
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

	sizes := map[string]int{}
	for _, s := range branding.Sizes {
		sizes[fmt.Sprintf("/brand/lse-logo-%d.png", s)] = s
	}
	for path, size := range sizes {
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
	for _, p := range []string{"/js/00-core.js", "/js/03-editor.js", "/js/99-init.js", "/app.css", "/theme.css"} {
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
	if len(all.Messages) != 17 {
		t.Fatalf("all mail across both accounts: want 17, got %d", len(all.Messages))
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
		FrameURL             string `json:"frameUrl"`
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

	if !strings.HasSuffix(newsletter.FrameURL, "/frame") {
		t.Fatalf("frameUrl %q", newsletter.FrameURL)
	}
	// The message is served as its own document so its image policy is the one in force, not the page's.
	for _, c := range []struct{ query, want string }{{"", "img-src data:;"}, {"?images=all", "img-src data: https: http:;"}, {"?images=none", "img-src data:;"}} {
		resp, err := h.client.Get(h.ts.URL + "/api/messages/" + itoa(int(found.ID)) + "/frame" + c.query)
		if err != nil {
			t.Fatal(err)
		}
		page, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		csp := resp.Header.Get("Content-Security-Policy")
		if resp.StatusCode != 200 || !strings.Contains(csp, c.want) || !strings.Contains(csp, "frame-ancestors 'self'") ||
			resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") ||
			!strings.Contains(string(page), "data:image/png;base64,") {
			t.Errorf("frame%s: %d csp=%q xfo=%q", c.query, resp.StatusCode, csp, resp.Header.Get("X-Frame-Options"))
		}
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
	if len(again.Messages) != 17 {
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

func TestMessageListSortAttachmentAndPreferences(t *testing.T) {
	h := newHarness(t)
	h.login()
	type row struct {
		ID        int64
		Subject   string
		HasAttach bool
		To        string
		Size      int64
	}
	type list struct{ Messages []row }
	get := func(q string) []row {
		var l list
		if code := h.get("/api/messages?limit=500&"+q, &l); code != 200 {
			t.Fatalf("%s: %d", q, code)
		}
		return l.Messages
	}

	all := get("")
	withAttach := 0
	for _, m := range all {
		if m.HasAttach {
			withAttach++
			if !strings.Contains(m.Subject, "agenda") {
				t.Fatalf("only the board agenda mail carries a file: %+v", m)
			}
		}
		if m.To == "" && !strings.Contains(m.Subject, "Re:") {
			t.Fatalf("recipient column data missing: %+v", m)
		}
	}
	if withAttach != 1 {
		t.Fatalf("attachment flag: %d messages", withAttach)
	}
	if first := get("sort=attach&dir=desc")[0]; !first.HasAttach {
		t.Fatalf("attachments first: %+v", first)
	}
	subj := get("sort=subject&dir=asc")
	for i := 1; i < len(subj); i++ {
		if strings.ToLower(subj[i-1].Subject) > strings.ToLower(subj[i].Subject) {
			t.Fatalf("not sorted by subject: %q before %q", subj[i-1].Subject, subj[i].Subject)
		}
	}
	size := get("sort=size&dir=desc")
	if size[0].Size < size[len(size)-1].Size {
		t.Fatal("not sorted by size")
	}
	if got := get("sort=%3BDROP+TABLE+messages&dir=asc"); len(got) != len(all) {
		t.Fatal("an unknown sort must fall back, not fail")
	}

	// preferences are stored on the server, not in the browser
	if code := h.postJSON("/api/prefs", `{"key":"columns","value":"[{\"id\":\"from\"}]"}`, nil); code != 204 {
		t.Fatalf("pref: %d", code)
	}
	var st struct{ Prefs map[string]string }
	h.get("/api/state", &st)
	if st.Prefs["columns"] != `[{"id":"from"}]` {
		t.Fatalf("prefs in state: %v", st.Prefs)
	}
	if code := h.postJSON("/api/prefs", `{"key":"password","value":"x"}`, nil); code != 400 {
		t.Fatalf("unknown key: %d", code)
	}
	if code := h.postJSON("/api/prefs", `{"key":"columns","value":"`+strings.Repeat("a", 9000)+`"}`, nil); code != 400 {
		t.Fatalf("too large: %d", code)
	}
}

func TestBulkActions(t *testing.T) {
	h := newHarness(t)
	h.login()
	type row struct {
		ID      int64
		Unread  bool
		Flagged bool
		Folder  string
	}
	list := func(q string) []row {
		var l struct{ Messages []row }
		h.get("/api/messages?limit=500&"+q, &l)
		return l.Messages
	}
	type result struct {
		Done   int
		Failed []struct {
			ID    int64
			Error string
		}
		Accounts []string
	}
	bulk := func(body string, out *result) int { return h.postJSON("/api/messages/bulk", body, out) }
	ids := func(rows []row) string {
		var s []string
		for _, r := range rows {
			s = append(s, itoa(int(r.ID)))
		}
		return strings.Join(s, ",")
	}

	inbox := list("account=store&folder=INBOX")
	three := inbox[:3]
	var res result
	if code := bulk(`{"ids":[`+ids(three)+`],"action":"read"}`, &res); code != 200 || res.Done != 3 || len(res.Failed) != 0 || len(res.Accounts) != 1 {
		t.Fatalf("read: %d %+v", code, res)
	}
	for _, r := range list("account=store&folder=INBOX")[:3] {
		if r.Unread {
			t.Fatal("all three must be read now")
		}
	}
	if code := bulk(`{"ids":[`+ids(three)+`],"action":"star"}`, &res); code != 200 {
		t.Fatal(code)
	}
	for _, r := range list("account=store&folder=INBOX")[:3] {
		if !r.Flagged {
			t.Fatal("starred")
		}
	}

	// spam: into the Junk folder; a message already there goes back to the inbox
	before := len(list(""))
	if code := bulk(`{"ids":[`+itoa(int(three[0].ID))+`,`+itoa(int(three[1].ID))+`],"action":"junk"}`, &res); code != 200 || res.Done != 2 {
		t.Fatalf("junk: %d %+v", code, res)
	}
	if len(list("")) != before-2 {
		t.Fatal("spam disappears from the lists at once")
	}
	junkRow := list("q=prize")[0]
	if code := bulk(`{"ids":[`+itoa(int(junkRow.ID))+`],"action":"junk"}`, &res); code != 200 || res.Done != 1 {
		t.Fatalf("not spam: %d %+v", code, res)
	}
	ops, _ := h.srv.ws.Mail.PendingMoves("store", "Junk")
	if len(ops) != 1 || ops[0].Kind != "notjunk" || ops[0].Dest != "INBOX" {
		t.Fatalf("a message in Junk goes back to the INBOX: %+v", ops)
	}

	// permanent deletion needs confirmation for the whole batch, and changes nothing without it
	trashRow := list("q=old+newsletter")[0]
	var errBody map[string]any
	rows := list("")
	n := len(rows)
	req := `{"ids":[` + itoa(int(trashRow.ID)) + `,` + itoa(int(rows[0].ID)) + `],"action":"trash"}`
	if code := h.postJSON("/api/messages/bulk", req, &errBody); code != 409 || errBody["needsConfirm"] != true {
		t.Fatalf("purge must ask first: %d %v", code, errBody)
	}
	if len(list("")) != n {
		t.Fatal("a refused batch must not change anything")
	}
	if code := bulk(strings.Replace(req, `}`, `,"confirmPurge":true}`, 1), &res); code != 200 || res.Done != 2 {
		t.Fatalf("confirmed: %d %+v", code, res)
	}

	if code := bulk(`{"ids":[999999],"action":"read"}`, &res); code != 200 || res.Done != 0 || len(res.Failed) != 1 {
		t.Fatalf("unknown message is reported, not fatal: %d %+v", code, res)
	}
	for _, bad := range []string{`{"ids":[],"action":"read"}`, `{"ids":[1],"action":"explode"}`, `nope`} {
		if code := bulk(bad, &res); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
}

func TestHeartbeatQuitsTheServerWhenNoWindowIsLeft(t *testing.T) {
	h := newHarness(t)
	h.login()
	if code := h.get("/api/ping", nil); code != 204 {
		t.Fatalf("ping: %d", code)
	}
	if h.srv.lastPing.Load() == 0 {
		t.Fatal("the heartbeat must be recorded")
	}
	h.srv.lastPing.Store(time.Now().Add(-time.Hour).Unix())
	h.srv.QuitWhenWindowsGone(time.Minute)
	select {
	case <-h.srv.quit:
	case <-time.After(8 * time.Second):
		t.Fatal("a server whose window sent no heartbeat for an hour must quit")
	}
}

type msgListT struct {
	Messages []struct{ ID int64 }
}

func TestMoveCopyAndEmptyFolder(t *testing.T) {
	h := newHarness(t)
	h.login()
	var inbox, trash msgListT
	h.get("/api/messages?account=store&folder=INBOX&limit=50", &inbox)
	h.get("/api/messages?account=store&folder=Trash&limit=50", &trash)
	if len(inbox.Messages) < 3 || len(trash.Messages) != 1 {
		t.Fatalf("demo data changed: %d inbox, %d trash", len(inbox.Messages), len(trash.Messages))
	}
	first := inbox.Messages[0].ID
	var res struct {
		Done   int
		Failed []struct{ ID int64 }
	}
	bulk := func(body string) int {
		res.Done, res.Failed = 0, nil
		return h.postJSON("/api/messages/bulk", body, &res)
	}

	if code := bulk(fmt.Sprintf(`{"ids":[%d],"action":"copy","dest":"Sent"}`, first)); code != 200 || res.Done != 1 {
		t.Fatalf("copy: %d %+v", code, res)
	}
	var again msgListT
	h.get("/api/messages?account=store&folder=INBOX&limit=50", &again)
	if len(again.Messages) != len(inbox.Messages) {
		t.Errorf("a copied message stays in its folder: %d -> %d", len(inbox.Messages), len(again.Messages))
	}
	if code := bulk(fmt.Sprintf(`{"ids":[%d],"action":"move","dest":"INBOX"}`, first)); code != 200 || res.Done != 0 || len(res.Failed) != 1 {
		t.Errorf("moving into the folder it is in must fail for that message: %d %+v", code, res)
	}
	if code := bulk(fmt.Sprintf(`{"ids":[%d],"action":"move","dest":"No such folder"}`, first)); code != 200 || res.Done != 0 || len(res.Failed) != 1 {
		t.Errorf("unknown folder: %d %+v", code, res)
	}
	if code := bulk(fmt.Sprintf(`{"ids":[%d],"action":"move"}`, first)); code != 400 {
		t.Errorf("move without a folder: %d", code)
	}
	if code := bulk(fmt.Sprintf(`{"ids":[%d],"action":"move","dest":"Sent"}`, first)); code != 200 || res.Done != 1 {
		t.Fatalf("move: %d %+v", code, res)
	}
	h.get("/api/messages?account=store&folder=INBOX&limit=50", &again)
	if len(again.Messages) != len(inbox.Messages)-1 {
		t.Errorf("a moved message leaves its folder at once: %d -> %d", len(inbox.Messages), len(again.Messages))
	}

	var out struct{ Purged int }
	if code := h.postJSON("/api/folders/empty", `{"account":"store","folder":"INBOX","confirm":true}`, nil); code != 409 {
		t.Errorf("only Trash and Junk can be emptied: %d", code)
	}
	if code := h.postJSON("/api/folders/empty", `{"account":"store","folder":"Trash"}`, nil); code != 400 {
		t.Errorf("emptying needs confirm: %d", code)
	}
	if code := h.postJSON("/api/folders/empty", `{"account":"store","folder":"Trash","confirm":true}`, &out); code != 200 || out.Purged != 1 {
		t.Fatalf("empty Trash: %d %+v", code, out)
	}
	var gone msgListT
	h.get("/api/messages?account=store&folder=Trash&limit=50", &gone)
	if len(gone.Messages) != 0 {
		t.Errorf("the emptied Trash must list nothing, has %d", len(gone.Messages))
	}
	if code := h.postJSON("/api/folders/empty", `{"account":"store","folder":"Trash","confirm":true}`, &out); code != 200 || out.Purged != 0 {
		t.Errorf("emptying an empty Trash: %d %+v", code, out)
	}
}
