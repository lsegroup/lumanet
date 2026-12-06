// SPDX-License-Identifier: Apache-2.0

package syncer

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"lse.group/lumanet/internal/db"
	"lse.group/lumanet/internal/mail/rebuild"
	"lse.group/lumanet/internal/mail/store"
)

const withPDF = "From: a@example.org\r\nTo: me@example.com\r\nSubject: Invoice\r\nDate: Mon, 07 Dec 2026 10:00:00 +0000\r\nMessage-ID: <inv@x>\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\nsee file\r\n" +
	"--b\r\nContent-Type: application/pdf; name=\"inv.pdf\"\r\nContent-Disposition: attachment; filename=\"inv.pdf\"\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQK\r\n--b--\r\n"

func TestAttachmentStatusIsRecordedAndCanBeBackfilled(t *testing.T) {
	user := imapmemserver.NewUser("me@example.com", "secret")
	user.Create("INBOX", nil)
	appendMsg(t, user, "INBOX", rfc822("a@example.org", "No file", 1))
	appendMsg(t, user, "INBOX", []byte(withPDF))
	addr := startServer(t, user)

	d, _ := db.Open(filepath.Join(t.TempDir(), "t.db"))
	defer d.Close()
	st, _ := store.New(d)
	emailDir := filepath.Join(t.TempDir(), "email")

	c, _ := imapclient.DialInsecure(addr, nil)
	defer c.Close()
	if err := Login(c, "me@example.com", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := SyncAll(context.Background(), c, "acct", emailDir, st, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	status := func() map[string]int {
		all, _ := st.Search(store.Query{})
		out := map[string]int{}
		for _, m := range all {
			out[m.Subject] = m.HasAttach
		}
		return out
	}
	if got := status(); got["No file"] != 0 || got["Invoice"] != 1 {
		t.Fatalf("recorded while downloading: %v", got)
	}

	// rows that predate the column are unknown (-1); mark one read, then fill in
	if _, err := d.Exec(`UPDATE messages SET has_attach = -1`); err != nil {
		t.Fatal(err)
	}
	inv, _ := st.Search(store.Query{Subject: "Invoice"})
	if _, err := st.SetFlag(inv[0].ID, `\Seen`, true); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.PendingAttachInfo("acct"); n != 2 {
		t.Fatalf("pending: %d", n)
	}
	if err := rebuild.BackfillAttachments(st, "acct", emailDir, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	if got := status(); got["No file"] != 0 || got["Invoice"] != 1 {
		t.Fatalf("after backfill: %v", got)
	}
	if n, _ := st.PendingAttachInfo("acct"); n != 0 {
		t.Fatalf("nothing may stay unknown: %d", n)
	}
	after, _ := st.Search(store.Query{Subject: "Invoice"})
	if after[0].Flags != `\Seen` {
		t.Fatalf("the backfill must not touch flags: %q", after[0].Flags)
	}
	if ops, _ := st.PendingFlags("acct", "INBOX"); len(ops) != 1 {
		t.Fatalf("the queued read change must survive: %+v", ops)
	}
}
