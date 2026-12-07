// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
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

// cutConn breaks the connection once a limit of received bytes is reached.
type cutConn struct {
	net.Conn
	left int
}

func (c *cutConn) Read(b []byte) (int, error) {
	if c.left <= 0 {
		c.Conn.Close()
		return 0, io.ErrUnexpectedEOF
	}
	if len(b) > c.left {
		b = b[:c.left]
	}
	n, err := c.Conn.Read(b)
	c.left -= n
	return n, err
}

func TestSyncReconnectsAfterAConnectionDrop(t *testing.T) {
	reconnectUnit = time.Millisecond
	defer func() { reconnectUnit = 3 * time.Second }()
	keyring.MockInit()
	t.Setenv("LUMANET_HOME", t.TempDir())
	ws, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	mem := imapmemserver.New()
	u := imapmemserver.NewUser("me@example.com", "secret")
	for _, box := range []string{"INBOX", "Work"} {
		u.Create(box, nil)
	}
	mem.AddUser(u)
	for i := 1; i <= 40; i++ {
		raw := fmt.Sprintf("From: a@example.org\r\nTo: me@example.com\r\nSubject: msg %02d\r\nDate: Mon, 07 Dec 2026 10:00:00 +0000\r\nMessage-ID: <m%d@x>\r\n\r\nbody number %d %s\r\n", i, i, i, strings.Repeat("x", 300))
		box := "INBOX"
		if i > 30 {
			box = "Work"
		}
		if _, err := u.Append(box, strings.NewReader(raw), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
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

	dials := 0
	ws.Dial = func(a config.Account) (*imapclient.Client, error) {
		dials++
		conn, err := net.Dial("tcp", net.JoinHostPort(a.Host, strconv.Itoa(a.Port)))
		if err != nil {
			return nil, err
		}
		if dials <= 2 { // the first two connections die part way through the download
			return imapclient.New(&cutConn{Conn: conn, left: 2500 * dials}, nil), nil
		}
		return imapclient.New(conn, nil), nil
	}
	acct := config.Account{Name: "work", Email: "me@example.com", Username: "me@example.com", Host: "127.0.0.1", Port: p}
	config.SetPassword("work", "secret")
	var logs []string
	if err := ws.SyncAccount(context.Background(), acct, What{Mail: true}, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }); err != nil {
		t.Fatalf("the sync must recover from dropped connections: %v\n%s", err, strings.Join(logs, "\n"))
	}
	if dials < 3 {
		t.Fatalf("it must have reconnected, dials=%d", dials)
	}
	all, _ := ws.Mail.Search(mailstore.Query{Limit: 100})
	if len(all) != 40 {
		t.Fatalf("every message must arrive exactly once: %d", len(all))
	}
	seen := map[string]bool{}
	for _, m := range all {
		k := fmt.Sprintf("%s/%d", m.Folder, m.UID)
		if seen[k] {
			t.Fatalf("duplicate %s", k)
		}
		seen[k] = true
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "Reconnecting") {
		t.Fatalf("the user must be told about the reconnect:\n%s", joined)
	}

	// a refused login is never retried
	dials = 100
	config.SetPassword("work", "wrong")
	before := dials
	_ = ws.SyncAccount(context.Background(), acct, What{Mail: true}, func(string, ...any) {})
	if dials-before != 1 {
		t.Fatalf("a wrong password must be tried exactly once, dials=%d", dials-before)
	}
}
