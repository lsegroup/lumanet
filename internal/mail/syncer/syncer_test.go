// SPDX-License-Identifier: Apache-2.0

package syncer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"lse.group/lumanet/internal/db"
	"lse.group/lumanet/internal/mail/mbox"
	"lse.group/lumanet/internal/mail/rebuild"
	"lse.group/lumanet/internal/mail/store"
)

func rfc822(from, subject string, day int) []byte {
	return []byte(fmt.Sprintf("From: %s\r\nTo: me@example.com\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%d-%s>\r\n\r\nbody\r\n",
		from, subject, time.Date(2026, 12, day, 10, 0, 0, 0, time.UTC).Format(time.RFC1123Z), day, subject))
}

func startServer(t *testing.T, user *imapmemserver.User) string {
	return startServerCaps(t, user)
}

// startServerCaps starts an in-memory IMAP server. It offers only IMAP4rev1
// unless extra capabilities (MOVE, UIDPLUS, ...) are given.
func startServerCaps(t *testing.T, user *imapmemserver.User, extra ...imap.Cap) string {
	t.Helper()
	mem := imapmemserver.New()
	mem.AddUser(user)
	var caps imap.CapSet
	if len(extra) > 0 {
		caps = imap.CapSet{imap.CapIMAP4rev1: {}}
		for _, c := range extra {
			caps[c] = struct{}{}
		}
	}
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		InsecureAuth: true,
		Caps:         caps,
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().String()
}

func appendMsg(t *testing.T, u *imapmemserver.User, box string, raw []byte) {
	t.Helper()
	if _, err := u.Append(box, newLiteral(raw), &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
}

type literal struct {
	*strings.Reader
	size int64
}

func (l literal) Size() int64 { return l.size }

func newLiteral(b []byte) imap.LiteralReader {
	return literal{strings.NewReader(string(b)), int64(len(b))}
}

func TestSyncAndSearch(t *testing.T) {
	user := imapmemserver.NewUser("me@example.com", "secret")
	for _, box := range []string{"INBOX", "Archive"} {
		if err := user.Create(box, nil); err != nil {
			t.Fatal(err)
		}
	}
	appendMsg(t, user, "INBOX", rfc822("Rebekah <rebekah@reddit.com>", "Solar call", 1))
	appendMsg(t, user, "INBOX", rfc822("noreply@mail.reddit.com", "Verify", 2))
	appendMsg(t, user, "INBOX", rfc822("news@notreddit.com", "Newsletter", 3))
	appendMsg(t, user, "Archive", rfc822("legal@reddit.com", "Policy", 4))
	addr := startServer(t, user)

	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	st, err := store.New(d)
	if err != nil {
		t.Fatal(err)
	}

	emailDir := filepath.Join(t.TempDir(), "email")
	run := func() {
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
	run()
	run() // second run must be idempotent

	inbox := filepath.Join(emailDir, "INBOX.mbox")
	n := 0
	if err := mbox.Scan(inbox, func(_ mbox.Location, msg []byte) error {
		n++
		if !strings.Contains(string(msg), "X-Lumanet-UID: ") || !strings.Contains(string(msg), "X-Lumanet-Folder: INBOX") {
			t.Errorf("mbox entry lacks lumanet headers: %q", msg)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("INBOX.mbox holds %d messages after two syncs, want 3 (no duplicates)", n)
	}
	if _, err := os.Stat(filepath.Join(emailDir, "Archive.mbox")); err != nil {
		t.Fatalf("Archive.mbox missing: %v", err)
	}
	policy, err := st.Search(store.Query{Subject: "policy"})
	if err != nil || len(policy) != 1 {
		t.Fatalf("policy search: %v %d", err, len(policy))
	}
	rel, err := st.FolderPath("acct", policy[0].Folder)
	if err != nil || rel != "Archive.mbox" {
		t.Fatalf("folder path %q err %v", rel, err)
	}
	body, err := mbox.Read(filepath.Join(emailDir, filepath.FromSlash(rel)), mbox.Location{Offset: policy[0].MboxOffset, Length: policy[0].MboxLen})
	if err != nil || !strings.Contains(string(body), "Subject: Policy") || !strings.Contains(string(body), "\nbody\n") {
		t.Fatalf("message read via index offsets is wrong: %v %q", err, body)
	}

	got, err := st.Search(store.Query{FromDomain: "reddit.com"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("from-domain reddit.com: want 3 (incl. subdomain and other folder, excl. notreddit.com), got %d: %+v", len(got), got)
	}
	for _, m := range got {
		if m.FromDomain == "notreddit.com" {
			t.Fatalf("notreddit.com must not match reddit.com")
		}
	}

	if got, _ = st.Search(store.Query{FromDomain: "@REDDIT.com", Folder: "archive"}); len(got) != 1 || got[0].Subject != "Policy" {
		t.Fatalf("domain+folder filter wrong: %+v", got)
	}
	if got, _ = st.Search(store.Query{Text: "newsletter"}); len(got) != 1 {
		t.Fatalf("fts: want 1, got %d", len(got))
	}
	if got, _ = st.Search(store.Query{From: "rebekah"}); len(got) != 1 {
		t.Fatalf("from substring: want 1, got %d", len(got))
	}
	if got, _ = st.Search(store.Query{Subject: `100%_"x"`}); len(got) != 0 {
		t.Fatalf("special chars must not break or match everything, got %d", len(got))
	}

	// The index is a cache: wipe it and rebuild from the mbox files only.
	before, _ := st.Search(store.Query{Limit: 100})
	if err := rebuild.Account(st, "acct", emailDir, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	after, err := st.Search(store.Query{Limit: 100})
	if err != nil || len(after) != len(before) || len(before) != 4 {
		t.Fatalf("rebuild: before %d after %d err %v", len(before), len(after), err)
	}
	key := func(m store.Message) string {
		return fmt.Sprintf("%s|%d|%s|%s|%s|%s", m.Folder, m.UID, m.Subject, m.FromAddr, m.FromDomain, m.Flags)
	}
	for i := range before {
		if key(before[i]) != key(after[i]) {
			t.Fatalf("rebuilt message %d differs:\n before %s\n after  %s", i, key(before[i]), key(after[i]))
		}
	}
	rel2, _ := st.FolderPath("acct", after[0].Folder)
	if _, err := mbox.Read(filepath.Join(emailDir, filepath.FromSlash(rel2)), mbox.Location{Offset: after[0].MboxOffset, Length: after[0].MboxLen}); err != nil {
		t.Fatalf("offsets after rebuild unreadable: %v", err)
	}
	if lastRel, uvOK := rel2, rel2 != ""; !uvOK {
		t.Fatalf("folder path lost after rebuild: %q", lastRel)
	}
	if _, last, _ := st.FolderState("acct", "INBOX"); last == 0 {
		t.Fatal("folder state (last UID) not restored by rebuild")
	}
}

func TestBadPasswordIsAuthError(t *testing.T) {
	user := imapmemserver.NewUser("me@example.com", "secret")
	addr := startServer(t, user)
	c, err := imapclient.DialInsecure(addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := Login(c, "me@example.com", "wrong"); !errors.Is(err, ErrAuth) {
		t.Fatalf("want ErrAuth, got %v", err)
	}
}
