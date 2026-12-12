// SPDX-License-Identifier: Apache-2.0

package syncer

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"lse.group/lumanet/internal/db"
	"lse.group/lumanet/internal/mail/store"
)

func TestCopyMoveToFolderAndEmptyTrash(t *testing.T) {
	for name, caps := range map[string][]imap.Cap{
		"MOVE and UIDPLUS":            {imap.CapUIDPlus, imap.CapMove},
		"UIDPLUS only (COPY+EXPUNGE)": {imap.CapUIDPlus},
	} {
		t.Run(name, func(t *testing.T) { copyMoveEmpty(t, caps...) })
	}
}

func copyMoveEmpty(t *testing.T, caps ...imap.Cap) {
	user := imapmemserver.NewUser("me@example.com", "secret")
	for _, box := range []string{"INBOX", "Trash", "Projects"} {
		user.Create(box, nil)
	}
	for i, subj := range []string{"One", "Two"} {
		appendMsg(t, user, "INBOX", rfc822("a@example.org", subj, i+1))
	}
	for i, subj := range []string{"Old A", "Old B", "Old C"} {
		appendMsg(t, user, "Trash", rfc822("a@example.org", subj, i+10))
	}
	addr := startServerCaps(t, user, caps...)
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
		if err := SyncAll(context.Background(), c, "acct", emailDir, st, func(string, ...any) {}); err != nil {
			t.Fatal(err)
		}
	}
	serverCount := func(box string) uint32 {
		t.Helper()
		c, _ := imapclient.DialInsecure(addr, nil)
		defer c.Close()
		Login(c, "me@example.com", "secret")
		sel, err := c.Select(box, nil).Wait()
		if err != nil {
			t.Fatal(err)
		}
		return sel.NumMessages
	}
	find := func(subject, folder string) (store.Message, bool) {
		all, _ := st.Search(store.Query{Subject: subject, FolderName: folder, Limit: 5})
		if len(all) == 0 {
			return store.Message{}, false
		}
		return all[0], true
	}
	count := func(folder string) int {
		all, _ := st.Search(store.Query{FolderName: folder, Limit: 100})
		return len(all)
	}

	sync()
	if count("Trash") != 3 {
		t.Fatalf("setup: %d messages in Trash", count("Trash"))
	}
	one, _ := find("One", "INBOX")
	two, _ := find("Two", "INBOX")

	if err := st.QueueTransfer(one.ID, "copy", "Projects"); err != nil {
		t.Fatal(err)
	}
	if _, ok := find("One", "INBOX"); !ok {
		t.Fatal("a copied message stays in its folder")
	}
	if err := st.QueueTransfer(two.ID, "move", "Projects"); err != nil {
		t.Fatal(err)
	}
	if _, ok := find("Two", "INBOX"); ok {
		t.Fatal("a moved message disappears from its folder at once")
	}
	if err := st.QueueTransfer(one.ID, "move", "Nowhere"); err != store.ErrNoSuchFolder {
		t.Fatalf("unknown folder: %v", err)
	}
	if err := st.QueueTransfer(one.ID, "copy", "INBOX"); err != store.ErrAlreadyThere {
		t.Fatalf("same folder: %v", err)
	}
	n, err := st.EmptyFolder("acct", "Trash")
	if err != nil || n != 3 {
		t.Fatalf("EmptyFolder: %d %v", n, err)
	}
	if count("Trash") != 0 {
		t.Fatal("an emptied folder is empty at once")
	}
	if serverCount("Trash") != 3 || serverCount("Projects") != 0 {
		t.Fatal("the server must not know before the sync")
	}

	sync()
	sync()
	if serverCount("INBOX") != 1 || serverCount("Projects") != 2 || serverCount("Trash") != 0 {
		t.Fatalf("server after sync: INBOX %d Projects %d Trash %d", serverCount("INBOX"), serverCount("Projects"), serverCount("Trash"))
	}
	if _, ok := find("One", "INBOX"); !ok {
		t.Error("the copied original must still be in the Inbox after the sync")
	}
	if _, ok := find("One", "Projects"); !ok {
		t.Error("the copy must appear in the target folder")
	}
	if _, ok := find("Two", "Projects"); !ok {
		t.Error("the moved message must appear in the target folder")
	}
	if _, ok := find("Two", "INBOX"); ok {
		t.Error("the moved message must be gone from the Inbox")
	}
	if n, _ := st.PendingChanges("acct"); n != 0 {
		t.Errorf("nothing should be pending after the sync, got %d", n)
	}
}
