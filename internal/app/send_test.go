// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/zalando/go-keyring"

	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/mail/send"
	mailstore "lse.group/lumanet/internal/mail/store"
)

// A message sent from lumanet is uploaded to the server's Sent folder on the
// next sync and then arrives in the local Sent mbox exactly once.
func TestSentCopyGoesToServerAndLocalMbox(t *testing.T) {
	keyring.MockInit()
	t.Setenv("LUMANET_HOME", t.TempDir())
	ws, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	mem := imapmemserver.New()
	u := imapmemserver.NewUser("me@example.com", "secret")
	for _, box := range []string{"INBOX", "Sent"} {
		u.Create(box, nil)
	}
	mem.AddUser(u)
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		InsecureAuth: true,
	})
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	go srv.Serve(ln)
	defer srv.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(port)
	ws.Dial = func(a config.Account) (*imapclient.Client, error) {
		return imapclient.DialInsecure(net.JoinHostPort(a.Host, strconv.Itoa(a.Port)), nil)
	}
	var delivered int
	ws.Deliver = func(context.Context, send.Server, string, []string, []byte) error { delivered++; return nil }

	acct := config.Account{Name: "work", Email: "me@example.com", Username: "me@example.com", Host: "127.0.0.1", Port: p}
	if err := config.SetPassword("work", "secret"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.SendMail(context.Background(), acct, Outgoing{Account: "work", To: "bob@example.net", Subject: "Quarterly numbers", Body: "Attached below.\nFrom the team"}); err != nil {
		t.Fatal(err)
	}
	if delivered != 1 {
		t.Fatalf("delivered %d", delivered)
	}

	logf := func(string, ...any) {}
	for i := 0; i < 2; i++ { // the second sync must not duplicate anything
		if err := ws.SyncAccount(context.Background(), acct, What{Mail: true}, logf); err != nil {
			t.Fatalf("sync %d: %v", i, err)
		}
	}
	if pending, _ := ws.Mail.PendingAppends("work"); len(pending) != 0 {
		t.Fatalf("queue must be empty after sync, %d left", len(pending))
	}
	hits, err := ws.Mail.Search(mailstore.Query{Subject: "Quarterly numbers"})
	if err != nil || len(hits) != 1 {
		t.Fatalf("the sent message must be indexed once: %v %d", err, len(hits))
	}
	if hits[0].Folder != "Sent" || !strings.Contains(hits[0].Flags, `\Seen`) || hits[0].FromAddr != "me@example.com" {
		t.Fatalf("sent message: %+v", hits[0])
	}
	body, err := ws.ReadMessage(hits[0].ID)
	if err != nil || !strings.Contains(string(body), "Attached below.") {
		t.Fatalf("body from the Sent mbox: %v %q", err, body)
	}
	if _, err := os.Stat(filepath.Join(ws.Layout.Email("work"), "Sent.mbox")); err != nil {
		t.Fatalf("Sent.mbox missing: %v", err)
	}
}
