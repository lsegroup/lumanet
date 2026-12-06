// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lse.group/lumanet/internal/auth"
	"lse.group/lumanet/internal/calendar"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/contacts"
	"lse.group/lumanet/internal/dav"
)

// Runs the real sync code against a real Radicale process, the same server
// software as production. Set LUMANET_RADICALE_LIB to a directory containing
// an installed radicale package to enable it.
func startRadicale(t *testing.T) string {
	lib := os.Getenv("LUMANET_RADICALE_LIB")
	if lib == "" {
		t.Skip("LUMANET_RADICALE_LIB not set")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "users"), []byte("tester:s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	cmd := exec.Command("python3", "-m", "radicale",
		"--server-hosts", addr,
		"--storage-filesystem-folder", filepath.Join(dir, "data"),
		"--auth-type", "htpasswd",
		"--auth-htpasswd-filename", filepath.Join(dir, "users"),
		"--auth-htpasswd-encryption", "plain",
		"--logging-level", "warning")
	cmd.Env = append(os.Environ(), "PYTHONPATH="+lib)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })

	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return "http://" + addr + "/"
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("radicale did not start")
	return ""
}

func davDo(t *testing.T, method, url, ctype, body string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.SetBasicAuth("tester", "s3cret")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("%s %s: %s", method, url, resp.Status)
	}
}

const recurring = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\nBEGIN:VEVENT\r\nUID:rec1\r\nDTSTAMP:20261201T000000Z\r\n" +
	"DTSTART:20261207T100000Z\r\nDTEND:20261207T103000Z\r\nRRULE:FREQ=DAILY;COUNT=3\r\nSUMMARY:Daily sync\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

func TestRadicaleEndToEnd(t *testing.T) {
	base := startRadicale(t)
	t.Setenv("LUMANET_HOME", t.TempDir())
	t.Setenv("LUMANET_PASSWORD_TEST", "s3cret")

	davDo(t, "MKCALENDAR", base+"tester/work/", "application/xml",
		`<?xml version="1.0"?><C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:set><D:prop>`+
			`<D:displayname>Work</D:displayname><C:supported-calendar-component-set><C:comp name="VEVENT"/></C:supported-calendar-component-set>`+
			`</D:prop></D:set></C:mkcalendar>`)
	davDo(t, "MKCOL", base+"tester/people/", "application/xml",
		`<?xml version="1.0"?><D:mkcol xmlns:D="DAV:" xmlns:CR="urn:ietf:params:xml:ns:carddav"><D:set><D:prop>`+
			`<D:resourcetype><D:collection/><CR:addressbook/></D:resourcetype><D:displayname>People</D:displayname>`+
			`</D:prop></D:set></D:mkcol>`)
	davDo(t, "PUT", base+"tester/work/rec1.ics", "text/calendar", recurring)

	ws, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	acct := config.Account{Name: "test", Username: "tester", DAVURL: base}
	ctx := context.Background()
	logf := func(f string, a ...any) { t.Logf(f, a...) }

	if err := ws.SyncAccount(ctx, acct, What{Calendar: true, Contacts: true}, logf); err != nil {
		t.Fatalf("first sync: %v", err)
	}

	hc, err := DAVHTTP(acct)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)
	if _, err := calendar.Create(ctx, hc, base, "test", ws.Calendar,
		calendar.NewEvent{Calendar: "Work", Title: "Board meeting", Location: "HQ", Start: start, End: start.Add(time.Hour)}, logf); err != nil {
		t.Fatalf("create event: %v", err)
	}
	if _, err := contacts.Create(ctx, hc, base, "test", ws.Contacts,
		contacts.NewContact{Book: "People", Name: "Rebekah Harral", Org: "Reddit", Emails: []string{"V.Rebekah.Harral@reddit.com"}, Phones: []string{"+1 555 0100"}}, logf); err != nil {
		t.Fatalf("create contact: %v", err)
	}

	from := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	cands, err := ws.Calendar.Candidates("test", from, to)
	if err != nil {
		t.Fatal(err)
	}
	occ, errs := calendar.Agenda(cands, from, to)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	var titles []string
	for _, o := range occ {
		titles = append(titles, fmt.Sprintf("%s %s", o.Start.UTC().Format("01-02T15:04"), o.Summary))
	}
	want := "12-07T10:00 Daily sync|12-08T10:00 Daily sync|12-09T10:00 Daily sync|12-09T14:00 Board meeting"
	if strings.Join(titles, "|") != want {
		t.Fatalf("agenda:\n got  %v\n want %s", titles, want)
	}

	found, err := ws.Contacts.Search(contacts.Query{Text: "reddit harral"})
	if err != nil || len(found) != 1 || found[0].Emails != "v.rebekah.harral@reddit.com" {
		books, _ := ws.Contacts.Books("")
		t.Fatalf("contacts search: %v %+v books=%+v", err, found, books)
	}

	// Source of truth: plain .ics / .vcf files under ~/.lumanet/<account>/.
	calDir := filepath.Join(ws.Layout.Calendar("test"), "Work")
	icsFiles, _ := filepath.Glob(filepath.Join(calDir, "*.ics"))
	vcfFiles, _ := filepath.Glob(filepath.Join(ws.Layout.Addressbook("test"), "People", "*.vcf"))
	if len(icsFiles) != 2 || len(vcfFiles) != 1 {
		t.Fatalf("files on disk: %d .ics (want 2), %d .vcf (want 1) under %s", len(icsFiles), len(vcfFiles), ws.Layout.Account("test"))
	}
	for _, f := range []string{filepath.Join(calDir, ".collection.json"), filepath.Join(ws.Layout.Addressbook("test"), "People", ".collection.json")} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("missing collection metadata: %v", err)
		}
	}

	// The index is disposable: rebuild it from the files and expect the same answers.
	if err := ws.Reindex(acct, What{Calendar: true, Contacts: true}, logf); err != nil {
		t.Fatalf("reindex: %v", err)
	}
	cands, _ = ws.Calendar.Candidates("test", from, to)
	occ, _ = calendar.Agenda(cands, from, to)
	var titles2 []string
	for _, o := range occ {
		titles2 = append(titles2, fmt.Sprintf("%s %s", o.Start.UTC().Format("01-02T15:04"), o.Summary))
	}
	if strings.Join(titles2, "|") != want {
		t.Fatalf("agenda after reindex:\n got  %v\n want %s", titles2, want)
	}
	if found, err := ws.Contacts.Search(contacts.Query{Text: "reddit harral"}); err != nil || len(found) != 1 {
		t.Fatalf("contacts after reindex: %v %+v", err, found)
	}

	// Server-side change and delete must arrive through the sync token.
	davDo(t, "DELETE", base+"tester/work/rec1.ics", "", "")
	if err := ws.SyncAccount(ctx, acct, What{Calendar: true}, logf); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	cands, _ = ws.Calendar.Candidates("test", from, to)
	if occ, _ := calendar.Agenda(cands, from, to); len(occ) != 1 || occ[0].Summary != "Board meeting" {
		t.Fatalf("after delete want only the board meeting, got %+v", occ)
	}
	if left, _ := filepath.Glob(filepath.Join(calDir, "*.ics")); len(left) != 1 {
		t.Fatalf("deleted event's file must be removed from disk, %d .ics left", len(left))
	}

	// A wrong password must come back as auth.ErrRejected and trip the client.
	t.Setenv("LUMANET_PASSWORD_TEST", "wrong")
	err = ws.SyncAccount(ctx, acct, What{Calendar: true, Contacts: true}, logf)
	if !IsAuthError(err) {
		t.Fatalf("wrong password: want auth error, got %v", err)
	}
	bad := dav.NewHTTPClient("tester", "wrong")
	if _, err := calendar.Create(ctx, bad, base, "test", ws.Calendar,
		calendar.NewEvent{Calendar: "Work", Title: "x", Start: start, End: start.Add(time.Hour)}, logf); err == nil || !errors.Is(err, auth.ErrRejected) {
		t.Fatalf("create with wrong password: want ErrRejected, got %v", err)
	}
}
