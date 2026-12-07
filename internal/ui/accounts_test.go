// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/zalando/go-keyring"

	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/contacts/thunderbird"
	"lse.group/lumanet/internal/discover"
)

type plain struct {
	*harness
	imapPort    string
	dialCalls   atomic.Int32
	davRequests atomic.Int32
	davURL      string
}

// newPlain starts a real (non-demo) server on an empty home with an in-memory
// IMAP server (user me@example.com / secret) and a fake CalDAV server.
func newPlain(t *testing.T) *plain {
	t.Helper()
	keyring.MockInit()
	t.Setenv("LUMANET_HOME", t.TempDir())
	ws, err := app.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })

	p := &plain{}
	mem := imapmemserver.New()
	u := imapmemserver.NewUser("me@example.com", "secret")
	u.Create("INBOX", nil)
	mem.AddUser(u)
	imapSrv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		InsecureAuth: true,
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go imapSrv.Serve(ln)
	t.Cleanup(func() { imapSrv.Close() })
	_, p.imapPort, _ = net.SplitHostPort(ln.Addr().String())
	ws.Dial = func(a config.Account) (*imapclient.Client, error) {
		p.dialCalls.Add(1)
		return imapclient.DialInsecure(net.JoinHostPort(a.Host, strconv.Itoa(a.Port)), nil)
	}

	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.davRequests.Add(1)
		if _, pw, ok := r.BasicAuth(); !ok || pw != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(207)
		w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/</d:href><d:propstat><d:prop>` +
			`<d:current-user-principal><d:href>/me/</d:href></d:current-user-principal></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`))
	}))
	t.Cleanup(dav.Close)
	p.davURL = dav.URL + "/"

	srv := New(ws, false)
	ts := httptest.NewUnstartedServer(nil)
	srv.host = ts.Listener.Addr().String()
	_, srv.port, _ = strings.Cut(srv.host, ":")
	ts.Config.Handler = srv.Handler()
	ts.Start()
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	p.harness = &harness{t: t, srv: srv, ts: ts, client: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	p.login()
	return p
}

func (p *plain) body(name, password string, dav bool) string {
	port, _ := strconv.Atoi(p.imapPort)
	m := map[string]any{"name": name, "email": "me@example.com", "host": "127.0.0.1", "port": port, "password": password, "displayName": "Test User"}
	if dav {
		m["davUrl"] = p.davURL
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func (p *plain) call(path, body string, out any) int {
	p.t.Helper()
	req, _ := http.NewRequest("POST", p.ts.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "lumanet")
	resp, err := p.client.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func TestAccountValidation(t *testing.T) {
	p := newPlain(t)
	bad := map[string]string{
		"name with space":          `{"name":"a b","email":"me@example.com","host":"mail.example.org","password":"x"}`,
		"no email":                 `{"name":"a","email":"nope","host":"mail.example.org","password":"x"}`,
		"host with path":           `{"name":"a","email":"me@example.com","host":"mail.example.org/x","password":"x"}`,
		"port out of range":        `{"name":"a","email":"me@example.com","host":"mail.example.org","port":70000,"password":"x"}`,
		"password over plain http": `{"name":"a","email":"me@example.com","host":"mail.example.org","davUrl":"http://mail.example.org/radicale/","password":"x"}`,
	}
	for what, body := range bad {
		if code := p.call("/api/accounts/test", body, nil); code != 400 {
			t.Errorf("%s: want 400, got %d", what, code)
		}
		if code := p.call("/api/accounts", body, nil); code != 400 {
			t.Errorf("%s (save): want 400, got %d", what, code)
		}
	}
	if p.dialCalls.Load() != 0 || p.davRequests.Load() != 0 {
		t.Fatal("invalid input must never reach a server")
	}
}

func TestConnectionTestMakesOneAttemptAndNeverRepeatsARejectedLogin(t *testing.T) {
	p := newPlain(t)

	var ok app.ConnectionResult
	if code := p.call("/api/accounts/test", p.body("work", "secret", true), &ok); code != 200 || !ok.IMAPOK || !ok.DAVChecked || !ok.DAVOK || ok.Rejected {
		t.Fatalf("good login: %d %+v", code, ok)
	}
	if p.dialCalls.Load() != 1 || p.davRequests.Load() != 1 {
		t.Fatalf("a test is one IMAP login and one DAV request, got %d and %d", p.dialCalls.Load(), p.davRequests.Load())
	}

	p.dialCalls.Store(0)
	p.davRequests.Store(0)
	var bad app.ConnectionResult
	if code := p.call("/api/accounts/test", p.body("work", "wrong", true), &bad); code != 200 || !bad.Rejected || bad.IMAPOK || bad.DAVChecked {
		t.Fatalf("wrong password: %d %+v", code, bad)
	}
	if p.davRequests.Load() != 0 {
		t.Fatal("DAV must not be tried after IMAP rejected the same password")
	}
	var again map[string]string
	if code := p.call("/api/accounts/test", p.body("work", "wrong", true), &again); code != 409 || !strings.Contains(again["error"], "already rejected") {
		t.Fatalf("the same rejected login must be refused: %d %v", code, again)
	}
	if p.dialCalls.Load() != 1 {
		t.Fatalf("the refused retry must not contact the server, dials=%d", p.dialCalls.Load())
	}
	if code := p.call("/api/accounts/test", p.body("work", "other-wrong", false), nil); code != 200 {
		t.Fatalf("a different password is a new attempt and is allowed, got %d", code)
	}

	// IMAP accepts, calendar server refuses: counted as rejected too.
	p.davRequests.Store(0)
	port, _ := strconv.Atoi(p.imapPort)
	davOnly := map[string]any{"name": "x", "email": "me@example.com", "host": "127.0.0.1", "port": port, "password": "secret", "davUrl": p.davURL}
	// make the fake DAV refuse by changing the user name it sees: wrong password is not possible with the same
	// password, so use a second DAV server that always answers 401
	always401 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer always401.Close()
	davOnly["davUrl"] = always401.URL + "/"
	b, _ := json.Marshal(davOnly)
	var res app.ConnectionResult
	if code := p.call("/api/accounts/test", string(b), &res); code != 200 || !res.IMAPOK || !res.Rejected || !res.DAVChecked || res.DAVOK {
		t.Fatalf("dav 401: %d %+v", code, res)
	}
}

func TestSaveEditRemoveAccount(t *testing.T) {
	p := newPlain(t)
	var out map[string]any

	if code := p.call("/api/accounts", p.body("work", "", false), nil); code != 400 {
		t.Fatalf("new account needs a password, got %d", code)
	}
	if code := p.call("/api/accounts", p.body("work", "secret", true), &out); code != 200 {
		t.Fatalf("save: %d %v", code, out)
	}
	if code := p.call("/api/accounts", p.body("work", "secret", true), nil); code != 409 {
		t.Fatalf("duplicate name: %d", code)
	}
	if pw, err := config.Password("work"); err != nil || pw != "secret" {
		t.Fatalf("password must be in the keyring: %q %v", pw, err)
	}
	cfg, _ := config.Load()
	a := cfg.Find("work")
	if a == nil || a.Host != "127.0.0.1" || a.Username != "me@example.com" || a.Port == 0 || a.DAVURL != p.davURL {
		t.Fatalf("saved account: %+v", a)
	}
	raw, _ := os.ReadFile(filepath.Join(os.Getenv("LUMANET_HOME"), "config.json"))
	if strings.Contains(string(raw), "secret") {
		t.Fatal("the password must never be written to config.json")
	}
	for _, d := range []string{"email", "addressbook", "calendar"} {
		if st, err := os.Stat(filepath.Join(os.Getenv("LUMANET_HOME"), "work", d)); err != nil || !st.IsDir() {
			t.Fatalf("account folder %s missing: %v", d, err)
		}
	}

	// blocked account: editing without a password keeps it blocked, a new password unblocks it
	cfg.Find("work").AuthBlocked = true
	cfg.Save()
	edit := func(password string) map[string]any {
		var m map[string]any
		json.Unmarshal([]byte(p.body("work", password, true)), &m)
		m["edit"] = true
		b, _ := json.Marshal(m)
		var res map[string]any
		if code := p.call("/api/accounts", string(b), &res); code != 200 {
			t.Fatalf("edit: %d %v", code, res)
		}
		return res
	}
	if res := edit(""); res["blocked"] != true {
		t.Fatalf("editing without a new password must keep the block: %v", res)
	}
	if res := edit("new-secret"); res["blocked"] != false {
		t.Fatalf("a new password unblocks: %v", res)
	}
	if pw, _ := config.Password("work"); pw != "new-secret" {
		t.Fatalf("keyring not updated: %q", pw)
	}

	if err := os.WriteFile(filepath.Join(os.Getenv("LUMANET_HOME"), "work", "email", "keep.txt"), []byte("mail"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := p.call("/api/accounts/work/remove", "", &out); code != 200 {
		t.Fatalf("remove: %d", code)
	}
	cfg, _ = config.Load()
	if cfg.Find("work") != nil {
		t.Fatal("account still configured")
	}
	if _, err := config.Password("work"); err == nil {
		t.Fatal("password must be deleted from the keyring")
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("LUMANET_HOME"), "work", "email", "keep.txt")); err != nil {
		t.Fatal("removing an account must keep the user's mail files on disk")
	}
	if code := p.call("/api/accounts/work/remove", "", nil); code != 404 {
		t.Fatalf("removing twice: %d", code)
	}
}

func TestAccountEndpointsRefusedInDemoMode(t *testing.T) {
	h := newHarness(t)
	h.login()
	if code := h.post("/api/accounts", `{"name":"a","email":"me@example.com","host":"x.example","password":"p"}`, lumanetHeader); code != 400 {
		t.Fatalf("demo mode must refuse account changes, got %d", code)
	}
}

func TestDiscoverEndpoint(t *testing.T) {
	p := newPlain(t)
	var asked []string
	p.srv.discover = func(_ context.Context, email string) (discover.Result, error) {
		asked = append(asked, email)
		if strings.HasSuffix(email, "@nowhere.example") {
			return discover.Result{}, errors.New("No mail server was found for nowhere.example.")
		}
		return discover.Result{Email: email, IMAPHost: "mail.example.org", IMAPPort: 993, IMAPVerified: true, SMTPHost: "mail.example.org", SMTPPort: 465, SMTPVerified: true,
			DAVURL: "https://mail.example.org/radicale/", DAVVerified: true, Source: "srv"}, nil
	}
	var out struct {
		Found  bool
		Error  string
		Result discover.Result
	}
	if code := p.call("/api/accounts/discover", `{"email":"ana@example.org"}`, &out); code != 200 || !out.Found || out.Result.IMAPHost != "mail.example.org" || out.Result.DAVURL == "" {
		t.Fatalf("found: %d %+v", code, out)
	}
	out = struct {
		Found  bool
		Error  string
		Result discover.Result
	}{}
	if code := p.call("/api/accounts/discover", `{"email":"x@nowhere.example"}`, &out); code != 200 || out.Found || !strings.Contains(out.Error, "No mail server") {
		t.Fatalf("not found must be a normal answer with a message: %d %+v", code, out)
	}
	if code := p.call("/api/accounts/discover", `not json`, nil); code != 400 {
		t.Fatalf("bad body: %d", code)
	}
	if len(asked) != 2 {
		t.Fatalf("asked %v", asked)
	}
	// discovery must never touch the mail server's login
	if p.dialCalls.Load() != 0 || p.davRequests.Load() != 0 {
		t.Fatal("discovery must not log in anywhere")
	}
}

func TestDiscoverRefusedInDemoMode(t *testing.T) {
	h := newHarness(t)
	h.login()
	if code := h.post("/api/accounts/discover", `{"email":"a@b.example"}`, lumanetHeader); code != 400 {
		t.Fatalf("demo mode: %d", code)
	}
}

func TestContactImportEndpointRules(t *testing.T) {
	p := newPlain(t)
	p.srv.thunderbirdSources = func() []thunderbird.Source {
		return []thunderbird.Source{{Label: "Personal Address Book", Path: "/known/abook.sqlite", Count: 3}}
	}
	var src struct{ Sources []thunderbird.Source }
	if code := p.get("/api/contacts/sources", &src); code != 200 || len(src.Sources) != 1 || src.Sources[0].Count != 3 {
		t.Fatalf("sources: %d %+v", code, src)
	}
	// no account with a calendar server yet
	if code := p.call("/api/contacts/import", `{"source":"file","vcf":"BEGIN:VCARD\nVERSION:3.0\nFN:A\nEMAIL:a@b.c\nEND:VCARD\n"}`, nil); code != 409 {
		t.Fatalf("without a DAV account: %d", code)
	}
	if code := p.call("/api/accounts", p.body("work", "secret", true), nil); code != 200 {
		t.Fatal(code)
	}
	if code := p.call("/api/contacts/import", `{"source":"thunderbird","paths":["/etc/passwd"]}`, nil); code != 400 {
		t.Fatalf("a path that the scan did not list must be refused, got %d", code)
	}
	if code := p.call("/api/contacts/import", `{"source":"file","vcf":"not a vcard at all"}`, nil); code != 400 {
		t.Fatalf("nothing to import: %d", code)
	}
	if code := p.call("/api/contacts/import", `{"source":"nope"}`, nil); code != 400 {
		t.Fatalf("unknown source: %d", code)
	}
	if code := p.call("/api/contacts/import", `garbage`, nil); code != 400 {
		t.Fatalf("garbage: %d", code)
	}
}

func TestContactImportRefusedInDemoMode(t *testing.T) {
	h := newHarness(t)
	h.login()
	if code := h.post("/api/contacts/import", `{"source":"file","vcf":"x"}`, lumanetHeader); code != 400 {
		t.Fatalf("demo: %d", code)
	}
}

func (p *plain) get(path string, out any) int { return p.harness.get(path, out) }

func TestEventAndContactWriteRules(t *testing.T) {
	p := newPlain(t)
	post := func(path, body string) int { return p.call(path, body, nil) }
	// no account with a calendar server yet
	if c := post("/api/calendar/events", `{"account":"work","calendar":"/x/","title":"T","start":"2026-12-09T10:00:00Z","end":"2026-12-09T11:00:00Z"}`); c != 404 {
		t.Fatalf("unknown account: %d", c)
	}
	if code := p.call("/api/accounts", p.body("work", "secret", true), nil); code != 200 {
		t.Fatal(code)
	}
	for what, body := range map[string]string{
		"no title":         `{"account":"work","calendar":"/x/","title":" ","start":"2026-12-09T10:00:00Z","end":"2026-12-09T11:00:00Z"}`,
		"ends before":      `{"account":"work","calendar":"/x/","title":"T","start":"2026-12-09T11:00:00Z","end":"2026-12-09T10:00:00Z"}`,
		"bad date":         `{"account":"work","calendar":"/x/","title":"T","start":"tomorrow","end":"later"}`,
		"all-day bad date": `{"account":"work","calendar":"/x/","title":"T","allDay":true,"start":"2026-12-09T10:00:00Z","end":"2026-12-10"}`,
		"garbage":          `nope`,
	} {
		if c := post("/api/calendar/events", body); c != 400 {
			t.Errorf("%s: want 400, got %d", what, c)
		}
	}
	if c := post("/api/calendar/events/delete", `{"account":"work"}`); c != 400 {
		t.Errorf("delete without an event: %d", c)
	}
	if c := post("/api/contacts/save", `{"account":"work"}`); c != 400 {
		t.Errorf("an empty contact: %d", c)
	}
	if c := post("/api/contacts/save", `{"id":999,"name":"x"}`); c != 404 {
		t.Errorf("unknown contact: %d", c)
	}
	if c := post("/api/contacts/999/delete", ``); c != 404 {
		t.Errorf("unknown contact delete: %d", c)
	}
	// a blocked account never writes
	cfg, _ := config.Load()
	cfg.Find("work").AuthBlocked = true
	cfg.Save()
	if c := post("/api/calendar/events", `{"account":"work","calendar":"/x/","title":"T","start":"2026-12-09T10:00:00Z","end":"2026-12-09T11:00:00Z"}`); c != 409 {
		t.Errorf("blocked account: %d", c)
	}
}

func TestEventAndContactWritesRefusedInDemoMode(t *testing.T) {
	h := newHarness(t)
	h.login()
	for _, path := range []string{"/api/calendar/events", "/api/calendar/events/delete", "/api/contacts/save"} {
		if c := h.post(path, `{"account":"store","title":"x","href":"/a"}`, lumanetHeader); c != 400 {
			t.Errorf("%s in demo mode: %d", path, c)
		}
	}
}

func TestSignatures(t *testing.T) {
	p := newPlain(t)
	if code := p.call("/api/accounts", p.body("work", "secret", false), nil); code != 200 {
		t.Fatal(code)
	}
	post := func(body string) int { return p.call("/api/accounts/signatures", body, nil) }
	good := `{"account":"work","default":"formal","signatures":[{"name":"formal","text":"Olaf Becker\r\nCEO, LSE Group\r\n+1 555 0100  \r\n\r\n"},{"name":"short","text":"Olaf"}]}`
	if c := post(good); c != 200 {
		t.Fatalf("save: %d", c)
	}
	var st struct {
		Accounts []struct {
			Name             string
			Signatures       []struct{ Name, Text string }
			DefaultSignature string
		}
	}
	p.get("/api/state", &st)
	a := st.Accounts[0]
	if len(a.Signatures) != 2 || a.DefaultSignature != "formal" || a.Signatures[0].Text != "Olaf Becker\nCEO, LSE Group\n+1 555 0100" {
		t.Fatalf("stored: %+v (line endings become \\n and trailing blanks are removed)", a)
	}
	for what, body := range map[string]string{
		"unknown account": `{"account":"nobody","signatures":[]}`,
		"no name":         `{"account":"work","signatures":[{"name":" ","text":"x"}]}`,
		"duplicate name":  `{"account":"work","signatures":[{"name":"A","text":"x"},{"name":"a","text":"y"}]}`,
		"unknown default": `{"account":"work","default":"nope","signatures":[{"name":"A","text":"x"}]}`,
		"too long":        `{"account":"work","signatures":[{"name":"A","text":"` + strings.Repeat("x", 9000) + `"}]}`,
		"garbage":         `nope`,
	} {
		if c := post(body); c == 200 {
			t.Errorf("%s must be refused", what)
		}
	}
	if c := post(`{"account":"work","signatures":[]}`); c != 200 {
		t.Fatal("removing all signatures must work")
	}
	p.get("/api/state", &st)
	if len(st.Accounts[0].Signatures) != 0 || st.Accounts[0].DefaultSignature != "" {
		t.Fatalf("cleared: %+v", st.Accounts[0])
	}
}
