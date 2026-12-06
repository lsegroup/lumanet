// SPDX-License-Identifier: Apache-2.0

package syncer

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"lse.group/lumanet/internal/db"
	"lse.group/lumanet/internal/mail/store"
)

func TestDeleteArchivePurgeRoundTrip(t *testing.T) {
	for name, caps := range map[string][]imap.Cap{
		"MOVE and UIDPLUS":            {imap.CapUIDPlus, imap.CapMove},
		"UIDPLUS only (COPY+EXPUNGE)": {imap.CapUIDPlus},
	} {
		t.Run(name, func(t *testing.T) { deleteArchivePurge(t, caps...) })
	}
}

func deleteArchivePurge(t *testing.T, caps ...imap.Cap) {
	user := imapmemserver.NewUser("me@example.com", "secret")
	for _, box := range []string{"INBOX", "Trash", "Archive"} {
		user.Create(box, nil)
	}
	for i, subj := range []string{"One", "Two", "Three"} {
		appendMsg(t, user, "INBOX", rfc822("a@example.org", subj, i+1))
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
	sync := func() error {
		c, err := imapclient.DialInsecure(addr, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if err := Login(c, "me@example.com", "secret"); err != nil {
			t.Fatal(err)
		}
		return SyncAll(context.Background(), c, "acct", emailDir, st, func(string, ...any) {})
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

	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if got := st.SpecialFolder("acct", "trash"); got != "Trash" {
		t.Fatalf("trash folder: %q", got)
	}
	if got := st.SpecialFolder("acct", "archive"); got != "Archive" {
		t.Fatalf("archive folder: %q", got)
	}

	// ---- delete -> Trash ----
	one, _ := find("One", "INBOX")
	action, dest, err := st.QueueMove(one.ID, "trash", false)
	if err != nil || action != "trash" || dest != "Trash" {
		t.Fatalf("QueueMove: %q %q %v", action, dest, err)
	}
	if _, ok := find("One", "INBOX"); ok {
		t.Fatal("a deleted message must disappear from the lists at once")
	}
	if n, _ := st.PendingChanges("acct"); n != 1 {
		t.Fatalf("pending: %d", n)
	}
	if serverCount("INBOX") != 3 {
		t.Fatal("the server must not know before the sync")
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if err := sync(); err != nil { // Trash is downloaded in the same or the next pass
		t.Fatal(err)
	}
	if serverCount("INBOX") != 2 || serverCount("Trash") != 1 {
		t.Fatalf("server after delete: INBOX %d (want 2), Trash %d (want 1)", serverCount("INBOX"), serverCount("Trash"))
	}
	inTrash, ok := find("One", "Trash")
	if !ok {
		t.Fatal("the deleted message must show up in the Trash folder")
	}
	if n, _ := st.PendingChanges("acct"); n != 0 {
		t.Fatalf("queue must be empty, %d left", n)
	}

	// ---- deleting from Trash needs confirmation, then removes it for good ----
	if _, _, err := st.QueueMove(inTrash.ID, "trash", false); !errors.Is(err, store.ErrNeedConfirm) {
		t.Fatalf("want ErrNeedConfirm, got %v", err)
	}
	if action, _, err := st.QueueMove(inTrash.ID, "trash", true); err != nil || action != "purge" {
		t.Fatalf("purge: %q %v", action, err)
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if serverCount("Trash") != 0 {
		t.Fatal("purge must remove the message on the server")
	}
	if _, ok := find("One", ""); ok {
		t.Fatal("the purged message must be gone locally too")
	}

	// ---- archive ----
	two, _ := find("Two", "INBOX")
	if action, dest, err := st.QueueMove(two.ID, "archive", false); err != nil || action != "archive" || dest != "Archive" {
		t.Fatalf("archive: %q %q %v", action, dest, err)
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if serverCount("Archive") != 1 || serverCount("INBOX") != 1 {
		t.Fatalf("server after archive: INBOX %d, Archive %d", serverCount("INBOX"), serverCount("Archive"))
	}
	if _, ok := find("Two", "Archive"); !ok {
		t.Fatal("archived message must be in the Archive folder locally")
	}
	if _, _, err := st.QueueMove(two.ID, "archive", false); err == nil {
		t.Fatal("moving a message that is not visible any more must fail")
	}

	// ---- a failing server step keeps the change queued and the message hidden ----
	three, _ := find("Three", "INBOX")
	if _, _, err := st.QueueMove(three.ID, "archive", false); err != nil {
		t.Fatal(err)
	}
	if err := user.Delete("Archive"); err != nil {
		t.Fatal(err)
	}
	if err := sync(); err == nil {
		t.Fatal("moving into a missing folder must report an error")
	}
	if n, _ := st.PendingChanges("acct"); n != 1 {
		t.Fatalf("the failed change must stay queued, pending=%d", n)
	}
	if _, ok := find("Three", "INBOX"); ok {
		t.Fatal("the message must stay hidden while its change is pending")
	}
	if serverCount("INBOX") != 1 {
		t.Fatal("nothing may have been lost on the server")
	}
	user.Create("Archive", nil)
	if err := sync(); err != nil {
		t.Fatalf("retry after the folder exists: %v", err)
	}
	if serverCount("INBOX") != 0 || serverCount("Archive") != 1 {
		t.Fatalf("after the retry: INBOX %d, Archive %d", serverCount("INBOX"), serverCount("Archive"))
	}
}

func TestNoTrashFolderIsAClearError(t *testing.T) {
	d, _ := db.Open(filepath.Join(t.TempDir(), "t.db"))
	defer d.Close()
	st, _ := store.New(d)
	st.Upsert([]store.Message{{Account: "a", Folder: "INBOX", UID: 1, Subject: "x"}})
	st.SetFolderState("a", "INBOX", "INBOX.mbox", 1, 1)
	all, _ := st.Search(store.Query{})
	if _, _, err := st.QueueMove(all[0].ID, "trash", false); !errors.Is(err, store.ErrNoSpecialFolder) {
		t.Fatalf("want ErrNoSpecialFolder, got %v", err)
	}
	if _, ok := func() (int, bool) { r, _ := st.Search(store.Query{}); return len(r), len(r) == 1 }(); !ok {
		t.Fatal("a refused delete must leave the message visible")
	}
}

// Without UIDPLUS a message cannot be removed safely (a plain EXPUNGE would also
// delete messages other clients flagged), so the change must be refused, kept
// queued, and nothing may be lost.
func TestPurgeWithoutUIDPlusIsRefused(t *testing.T) {
	user := imapmemserver.NewUser("me@example.com", "secret")
	for _, box := range []string{"INBOX", "Trash"} {
		user.Create(box, nil)
	}
	appendMsg(t, user, "Trash", rfc822("a@example.org", "Old", 1))
	addr := startServerCaps(t, user, imap.CapMove) // MOVE but no UIDPLUS

	d, _ := db.Open(filepath.Join(t.TempDir(), "t.db"))
	defer d.Close()
	st, _ := store.New(d)
	emailDir := filepath.Join(t.TempDir(), "email")
	sync := func() error {
		c, _ := imapclient.DialInsecure(addr, nil)
		defer c.Close()
		Login(c, "me@example.com", "secret")
		return SyncAll(context.Background(), c, "acct", emailDir, st, func(string, ...any) {})
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	old, _ := st.Search(store.Query{Subject: "Old"})
	if _, _, err := st.QueueMove(old[0].ID, "trash", true); err != nil {
		t.Fatal(err)
	}
	err := sync()
	if err == nil || !strings.Contains(err.Error(), "UIDPLUS") {
		t.Fatalf("want a clear UIDPLUS error, got %v", err)
	}
	if n, _ := st.PendingChanges("acct"); n != 1 {
		t.Fatalf("the change must stay queued: %d", n)
	}
	c, _ := imapclient.DialInsecure(addr, nil)
	defer c.Close()
	Login(c, "me@example.com", "secret")
	if sel, _ := c.Select("Trash", nil).Wait(); sel.NumMessages != 1 {
		t.Fatalf("the message must still be on the server: %d", sel.NumMessages)
	}
}
