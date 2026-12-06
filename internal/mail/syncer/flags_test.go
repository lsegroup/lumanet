// SPDX-License-Identifier: Apache-2.0

package syncer

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"lse.group/lumanet/internal/db"
	"lse.group/lumanet/internal/mail/store"
)

func TestReadAndStarFlagsRoundTrip(t *testing.T) {
	user := imapmemserver.NewUser("me@example.com", "secret")
	user.Create("INBOX", nil)
	appendMsg(t, user, "INBOX", rfc822("a@example.org", "First", 1))
	appendMsg(t, user, "INBOX", rfc822("b@example.org", "Second", 2))
	addr := startServer(t, user)

	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	st, err := store.New(d)
	if err != nil {
		t.Fatal(err)
	}
	emailDir := filepath.Join(t.TempDir(), "email")
	logf := func(string, ...any) {}
	sync := func() {
		t.Helper()
		c, err := imapclient.DialInsecure(addr, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if err := Login(c, "me@example.com", "secret"); err != nil {
			t.Fatal(err)
		}
		if err := SyncAll(context.Background(), c, "acct", emailDir, st, logf); err != nil {
			t.Fatal(err)
		}
	}
	serverFlags := func(uid imap.UID) string {
		t.Helper()
		c, err := imapclient.DialInsecure(addr, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if err := Login(c, "me@example.com", "secret"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Select("INBOX", nil).Wait(); err != nil {
			t.Fatal(err)
		}
		var set imap.UIDSet
		set.AddNum(uid)
		bufs, err := c.Fetch(set, &imap.FetchOptions{UID: true, Flags: true}).Collect()
		if err != nil || len(bufs) != 1 {
			t.Fatalf("fetch: %v %d", err, len(bufs))
		}
		var f []string
		for _, x := range bufs[0].Flags {
			f = append(f, string(x))
		}
		return store.NormFlags(strings.Join(f, " "))
	}
	byUID := func(uid uint32) store.Message {
		t.Helper()
		all, _ := st.Search(store.Query{Limit: 10})
		for _, m := range all {
			if m.UID == uid {
				return m
			}
		}
		t.Fatalf("no message with uid %d", uid)
		return store.Message{}
	}

	sync()
	first, second := byUID(1), byUID(2)
	if strings.Contains(first.Flags, `\Seen`) {
		t.Fatalf("starts unread: %q", first.Flags)
	}

	// local change -> visible at once, queued, delivered at the next sync
	if flags, err := st.SetFlag(first.ID, `\Seen`, true); err != nil || flags != `\Seen` {
		t.Fatalf("SetFlag: %q %v", flags, err)
	}
	if byUID(1).Flags != `\Seen` {
		t.Fatal("the index must change immediately")
	}
	if ops, _ := st.PendingFlags("acct", "INBOX"); len(ops) != 1 || !ops[0].Add || ops[0].UID != 1 {
		t.Fatalf("queued ops: %+v", ops)
	}
	if got := serverFlags(1); got != "" {
		t.Fatalf("the server must not know yet: %q", got)
	}
	sync()
	if got := serverFlags(1); got != `\Seen` {
		t.Fatalf("server flags after sync: %q", got)
	}
	if ops, _ := st.PendingFlags("acct", "INBOX"); len(ops) != 0 {
		t.Fatalf("queue must be empty after the server accepted the change: %+v", ops)
	}
	if byUID(1).Flags != `\Seen` {
		t.Fatalf("local flags must stay after the round trip: %q", byUID(1).Flags)
	}

	// change made on the server (webmail, phone) -> arrives locally
	c, _ := imapclient.DialInsecure(addr, nil)
	defer c.Close()
	Login(c, "me@example.com", "secret")
	c.Select("INBOX", nil).Wait()
	var set imap.UIDSet
	set.AddNum(2)
	if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagFlagged, imap.FlagSeen}}, nil).Close(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(second.Flags, `\Flagged`) {
		t.Fatal("precondition")
	}
	sync()
	if got := store.NormFlags(byUID(2).Flags); got != `\Flagged \Seen` {
		t.Fatalf("server-side change not pulled in: %q", got)
	}

	// marking read then unread again leaves the server consistent (unread)
	st.SetFlag(first.ID, `\Seen`, false)
	st.SetFlag(first.ID, `\Seen`, true)
	st.SetFlag(first.ID, `\Seen`, false)
	if ops, _ := st.PendingFlags("acct", "INBOX"); len(ops) != 1 || ops[0].Add {
		t.Fatalf("only the last intent may be queued: %+v", ops)
	}
	sync()
	if got := serverFlags(1); got != "" {
		t.Fatalf("server should be unread again: %q", got)
	}
}
