// SPDX-License-Identifier: Apache-2.0

package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openRaw(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func newStore(t *testing.T) *Store {
	t.Helper()
	st, err := New(openRaw(t))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// An index created before has_attach existed must be upgraded in place: every
// row survives, nothing is lost, and the new column starts as "unknown".
func TestMigrationKeepsExistingData(t *testing.T) {
	db := openRaw(t)
	old := strings.Replace(schema, "	has_attach  INTEGER NOT NULL DEFAULT -1,\n", "", 1)
	if old == schema {
		t.Fatal("test setup: schema no longer contains the has_attach line")
	}
	if _, err := db.Exec(old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO messages (account, folder, uid, date, from_addr, from_domain, subject, flags, size, mbox_offset, mbox_len)
		VALUES ('a', 'INBOX', 7, 1000, 'x@y.z', 'y.z', 'Old message', '\Seen', 123, 50, 60)`); err != nil {
		t.Fatal(err)
	}

	st, err := New(db)
	if err != nil {
		t.Fatalf("upgrade failed: %v", err)
	}
	if _, err := New(db); err != nil {
		t.Fatalf("running the upgrade twice must be harmless: %v", err)
	}
	all, err := st.Search(Query{})
	if err != nil || len(all) != 1 {
		t.Fatalf("search after upgrade: %v %d", err, len(all))
	}
	m := all[0]
	if m.Subject != "Old message" || m.UID != 7 || m.Flags != `\Seen` || m.MboxOffset != 50 || m.MboxLen != 60 || m.HasAttach != -1 {
		t.Fatalf("existing row changed by the upgrade: %+v", m)
	}
	if n, _ := st.PendingAttachInfo("a"); n != 1 {
		t.Fatalf("pending attachment info: %d", n)
	}
	if err := st.SetAttach("a", "INBOX", map[uint32]bool{7: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Search(Query{}); got[0].HasAttach != 1 {
		t.Fatal("SetAttach did not stick")
	}
	// downloading the same message again must not erase what is known
	if err := st.Upsert([]Message{{Account: "a", Folder: "INBOX", UID: 7, Date: time.Unix(1000, 0), Subject: "Old message", HasAttach: -1}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Search(Query{}); got[0].HasAttach != 1 {
		t.Fatal("an unknown value must not overwrite a known one")
	}
}

func TestSortUsesOnlyFixedExpressions(t *testing.T) {
	st := newStore(t)
	st.Upsert([]Message{
		{Account: "a", Folder: "INBOX", UID: 1, Date: time.Unix(100, 0), FromName: "Charlie", FromAddr: "c@x.y", Subject: "banana", Size: 300, Flags: `\Seen`, HasAttach: 0},
		{Account: "a", Folder: "INBOX", UID: 2, Date: time.Unix(300, 0), FromName: "alice", FromAddr: "a@x.y", Subject: "Cherry", Size: 100, Flags: `\Seen \Flagged`, HasAttach: 1},
		{Account: "a", Folder: "Work", UID: 3, Date: time.Unix(200, 0), FromName: "Bob", FromAddr: "b@x.y", Subject: "apple", Size: 200, Flags: "", HasAttach: 1},
	})
	subjects := func(q Query) string {
		got, err := st.Search(q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range got {
			out = append(out, m.Subject)
		}
		return strings.Join(out, ",")
	}
	cases := []struct {
		q    Query
		want string
	}{
		{Query{}, "Cherry,apple,banana"}, // newest first by default
		{Query{Sort: "date", Asc: true}, "banana,apple,Cherry"},
		{Query{Sort: "from", Asc: true}, "Cherry,apple,banana"},    // alice, Bob, Charlie (case-insensitive)
		{Query{Sort: "subject", Asc: true}, "apple,banana,Cherry"}, // case-insensitive
		{Query{Sort: "size", Asc: false}, "banana,apple,Cherry"},
		{Query{Sort: "folder", Asc: true}, "Cherry,banana,apple"}, // INBOX (newest first) then Work
		{Query{Sort: "star", Asc: false}, "Cherry,apple,banana"},
		{Query{Sort: "read", Asc: false}, "apple,Cherry,banana"}, // unread first
	}
	for _, c := range cases {
		if got := subjects(c.q); got != c.want {
			t.Errorf("%+v: got %s, want %s", c.q, got, c.want)
		}
	}
	// attachments first, among equals newest first
	if got := subjects(Query{Sort: "attach", Asc: false}); !strings.HasPrefix(got, "Cherry,apple") {
		t.Errorf("attachment sort: %s", got)
	}
	for _, evil := range []string{"date; DROP TABLE messages", "1; --", "subject, (select 1)", ""} {
		if got := subjects(Query{Sort: evil}); got != "Cherry,apple,banana" {
			t.Errorf("unknown sort %q must fall back to newest first, got %s", evil, got)
		}
	}
	if all, _ := st.Search(Query{}); len(all) != 3 {
		t.Fatal("the table must be intact")
	}
}

func TestSpamAndNotSpam(t *testing.T) {
	st := newStore(t)
	// the user's real server names the folder "spam" and has no \Junk attribute
	for _, f := range []string{"INBOX", "spam", "Trash"} {
		st.SetFolderState("a", f, f+".mbox", 1, 1)
	}
	st.Upsert([]Message{
		{Account: "a", Folder: "INBOX", UID: 1, Subject: "junk mail", Date: time.Unix(1, 0)},
		{Account: "a", Folder: "spam", UID: 1, Subject: "wrongly flagged", Date: time.Unix(2, 0)},
	})
	find := func(subject string) int64 {
		r, _ := st.Search(Query{Subject: subject})
		return r[0].ID
	}
	if action, dest, err := st.QueueMove(find("junk mail"), "junk", false); err != nil || action != "junk" || dest != "spam" {
		t.Fatalf("mark as spam: %q %q %v", action, dest, err)
	}
	if action, dest, err := st.QueueMove(find("wrongly"), "junk", false); err != nil || action != "notjunk" || dest != "INBOX" {
		t.Fatalf("a message already in the junk folder goes back to the inbox: %q %q %v", action, dest, err)
	}
	if ops, _ := st.PendingMoves("a", "INBOX"); len(ops) != 1 || ops[0].Kind != "junk" || ops[0].Dest != "spam" {
		t.Fatalf("queued: %+v", ops)
	}
	if ops, _ := st.PendingMoves("a", "spam"); len(ops) != 1 || ops[0].Kind != "notjunk" || ops[0].Dest != "INBOX" {
		t.Fatalf("queued: %+v", ops)
	}

	st2 := newStore(t)
	st2.SetFolderState("b", "INBOX", "INBOX.mbox", 1, 1)
	st2.Upsert([]Message{{Account: "b", Folder: "INBOX", UID: 1, Subject: "x", Date: time.Unix(1, 0)}})
	r, _ := st2.Search(Query{})
	if _, _, err := st2.QueueMove(r[0].ID, "junk", false); !errors.Is(err, ErrNoSpecialFolder) {
		t.Fatalf("no junk folder: %v", err)
	}
}

// Regression: a kind without a special-use attribute (the inbox) used to match
// the first folder whose attribute was empty, which is every folder on servers
// that do not announce special-use roles.
func TestInboxLookupNeverMatchesAnEmptyAttribute(t *testing.T) {
	st := newStore(t)
	for _, f := range []string{"Archive/2026", "Property's", "INBOX", "spam"} {
		st.SetFolderState("a", f, f+".mbox", 1, 1)
	}
	if got := st.SpecialFolder("a", "inbox"); got != "INBOX" {
		t.Fatalf("inbox: %q", got)
	}
	if got := st.SpecialFolder("a", "junk"); got != "spam" {
		t.Fatalf("junk: %q", got)
	}
	if got := st.SpecialFolder("a", "trash"); got != "" {
		t.Fatalf("no trash folder exists, got %q", got)
	}
}
