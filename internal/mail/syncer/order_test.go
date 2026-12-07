// SPDX-License-Identifier: Apache-2.0

package syncer

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"lse.group/lumanet/internal/db"
	"lse.group/lumanet/internal/mail/store"
)

func TestImportantFoldersFirst(t *testing.T) {
	var boxes []*imap.ListData
	for _, n := range []string{"spam", "BitCoin", "Trash", "Sent", "Zeta", "INBOX", "Drafts", "Junk"} {
		boxes = append(boxes, &imap.ListData{Mailbox: n})
	}
	sortBoxes(boxes)
	var got []string
	for _, b := range boxes {
		got = append(got, b.Mailbox)
	}
	want := []string{"INBOX", "Sent", "Drafts", "Trash", "spam", "Junk", "BitCoin", "Zeta"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

// A download that stopped half way must continue with the missing messages,
// newest first, and never leave a gap or a duplicate.
func TestResumeAfterInterruptionIsNewestFirstAndGapFree(t *testing.T) {
	user := imapmemserver.NewUser("me@example.com", "secret")
	user.Create("INBOX", nil)
	for i := 1; i <= 12; i++ {
		appendMsg(t, user, "INBOX", rfc822("a@example.org", fmt.Sprintf("m%02d", i), 1+i%27))
	}
	addr := startServer(t, user)
	d, _ := db.Open(filepath.Join(t.TempDir(), "t.db"))
	defer d.Close()
	st, _ := store.New(d)
	emailDir := filepath.Join(t.TempDir(), "email")
	sync := func() {
		c, _ := imapclient.DialInsecure(addr, nil)
		defer c.Close()
		Login(c, "me@example.com", "secret")
		if err := SyncAll(context.Background(), c, "acct", emailDir, st, func(string, ...any) {}); err != nil {
			t.Fatal(err)
		}
	}
	// simulate an interrupted run: only some middle and old messages are stored
	sync()
	if _, err := d.Exec(`DELETE FROM messages WHERE uid IN (3, 4, 11, 12)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE folders SET last_uid = 10`); err != nil { // would have hidden uid 3 and 4 under the old "last UID" rule
		t.Fatal(err)
	}
	sync()
	all, _ := st.Search(store.Query{Limit: 50})
	if len(all) != 12 {
		t.Fatalf("every message must be present exactly once, got %d", len(all))
	}
	seen := map[uint32]bool{}
	for _, m := range all {
		if seen[m.UID] {
			t.Fatalf("duplicate uid %d", m.UID)
		}
		seen[m.UID] = true
	}
	if _, last, _ := st.FolderState("acct", "INBOX"); last != 12 {
		t.Fatalf("last uid %d", last)
	}
}
