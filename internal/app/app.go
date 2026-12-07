// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"

	"lse.group/lumanet/internal/auth"
	"lse.group/lumanet/internal/calendar"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/contacts"
	"lse.group/lumanet/internal/dav"
	"lse.group/lumanet/internal/db"
	"lse.group/lumanet/internal/layout"
	"lse.group/lumanet/internal/mail/mbox"
	"lse.group/lumanet/internal/mail/rebuild"
	"lse.group/lumanet/internal/mail/send"
	mailstore "lse.group/lumanet/internal/mail/store"
	"lse.group/lumanet/internal/mail/syncer"
)

type Workspace struct {
	// Dial opens the IMAP connection; tests replace it.
	Dial func(config.Account) (*imapclient.Client, error)
	// Deliver sends a message over SMTP; tests replace it.
	Deliver  func(ctx context.Context, s send.Server, from string, rcpts []string, raw []byte) error
	Layout   layout.Layout
	DB       *sql.DB
	Mail     *mailstore.Store
	Calendar *calendar.Store
	Contacts *contacts.Store
}

func Open() (*Workspace, error) {
	l, err := layout.Default()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(l.Root, 0o700); err != nil {
		return nil, err
	}
	d, err := db.Open(l.IndexDB())
	if err != nil {
		return nil, err
	}
	w := &Workspace{Layout: l, DB: d, Dial: syncer.Connect, Deliver: send.Deliver}
	if w.Mail, err = mailstore.New(d); err != nil {
		d.Close()
		return nil, err
	}
	if w.Calendar, err = calendar.New(d); err != nil {
		d.Close()
		return nil, err
	}
	if w.Contacts, err = contacts.New(d); err != nil {
		d.Close()
		return nil, err
	}
	w.Calendar.SetRoot(l.Calendar)
	w.Contacts.SetRoot(l.Addressbook)
	return w, nil
}

func (w *Workspace) Close() error { return w.DB.Close() }

type What struct{ Mail, Calendar, Contacts bool }

var Everything = What{Mail: true, Calendar: true, Contacts: true}

func IsAuthError(err error) bool { return auth.IsRejected(err) }

// SyncAccount syncs the selected modules of one account. It stops at the first
// authentication rejection and returns it so the caller can block the account.
func (w *Workspace) SyncAccount(ctx context.Context, acct config.Account, what What, logf func(string, ...any)) error {
	pw, err := config.Password(acct.Name)
	if err != nil {
		return fmt.Errorf("no stored password (%v)", err)
	}
	var errs []error
	keep := func(module string, err error) error {
		if err == nil {
			return nil
		}
		if IsAuthError(err) {
			return err
		}
		errs = append(errs, fmt.Errorf("%s: %w", module, err))
		return nil
	}

	// Calendar and contacts are small and quick: they go first, so they are never stuck
	// behind a mail download that can take hours.
	if acct.DAVURL != "" && (what.Calendar || what.Contacts) {
		if err := w.Layout.Ensure(acct.Name); err != nil {
			return err
		}
		hc := dav.NewHTTPClient(acct.Username, pw)
		if what.Calendar {
			if err := keep("calendar", calendar.Sync(ctx, hc, acct.DAVURL, acct.Name, w.Calendar, logf)); err != nil {
				return err
			}
		}
		if what.Contacts {
			if err := keep("contacts", contacts.Sync(ctx, hc, acct.DAVURL, acct.Name, w.Contacts, logf)); err != nil {
				return err
			}
		}
	}
	if what.Mail {
		if err := keep("mail", w.syncMail(ctx, acct, pw, logf)); err != nil {
			return err
		}
	}
	return errors.Join(errs...)
}

// reconnectUnit scales the pause before a reconnect; tests make it tiny.
var reconnectUnit = 3 * time.Second

// syncMail downloads the account's mail. A lost connection (the server hung up,
// the network dropped) is not the end: it reconnects and continues, because the
// download resumes exactly where it stopped. Only successful logins are repeated;
// a refused login still stops everything at once.
func (w *Workspace) syncMail(ctx context.Context, acct config.Account, pw string, logf func(string, ...any)) error {
	if err := w.Layout.Ensure(acct.Name); err != nil {
		return err
	}
	const attempts = 6
	var err error
	for try := 1; try <= attempts; try++ {
		err = w.syncMailOnce(ctx, acct, pw, logf)
		if err == nil || IsAuthError(err) || !syncer.IsTransient(err) || ctx.Err() != nil {
			return err
		}
		if try == attempts {
			break
		}
		wait := time.Duration(try*try) * reconnectUnit
		logf("%s: the connection was lost (%v). Reconnecting in %s and continuing (%d of %d)…", acct.Name, err, wait, try, attempts-1)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

func (w *Workspace) syncMailOnce(ctx context.Context, acct config.Account, pw string, logf func(string, ...any)) error {
	c, err := w.Dial(acct)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer c.Close()
	if err := syncer.Login(c, acct.Username, pw); err != nil {
		return err
	}
	defer func() { c.Logout().Wait() }() // a plain `defer c.Logout().Wait()` would send LOGOUT right now
	return syncer.SyncAll(ctx, c, acct.Name, w.Layout.Email(acct.Name), w.Mail, logf)
}

// DAVHTTP returns the guarded HTTP client used for CalDAV/CardDAV writes.
func DAVHTTP(acct config.Account) (webdav.HTTPClient, error) {
	if acct.DAVURL == "" {
		return nil, fmt.Errorf("account %q has no dav_url", acct.Name)
	}
	pw, err := config.Password(acct.Name)
	if err != nil {
		return nil, fmt.Errorf("no stored password (%v)", err)
	}
	return dav.NewHTTPClient(acct.Username, pw), nil
}

// Reindex rebuilds the disposable search index of one account from the files
// in ~/.lumanet/<account>/ (mbox, .ics, .vcf).
func (w *Workspace) Reindex(acct config.Account, what What, logf func(string, ...any)) error {
	if what.Mail {
		if err := rebuild.Account(w.Mail, acct.Name, w.Layout.Email(acct.Name), logf); err != nil {
			return fmt.Errorf("mail: %w", err)
		}
	}
	if what.Calendar {
		if err := calendar.Rebuild(w.Calendar, acct.Name, w.Layout.Calendar(acct.Name), logf); err != nil {
			return fmt.Errorf("calendar: %w", err)
		}
	}
	if what.Contacts {
		if err := contacts.Rebuild(w.Contacts, acct.Name, w.Layout.Addressbook(acct.Name), logf); err != nil {
			return fmt.Errorf("contacts: %w", err)
		}
	}
	return nil
}

// ReadMessage returns a stored message (RFC 822, CRLF line endings) from its mbox file.
func (w *Workspace) ReadMessage(id int64) ([]byte, error) {
	m, err := w.Mail.Get(id)
	if err != nil {
		return nil, fmt.Errorf("no message %d: %w", id, err)
	}
	rel, err := w.Mail.FolderPath(m.Account, m.Folder)
	if err != nil {
		return nil, err
	}
	raw, err := mbox.Read(filepath.Join(w.Layout.Email(m.Account), filepath.FromSlash(rel)),
		mbox.Location{Offset: m.MboxOffset, Length: m.MboxLen})
	if err != nil {
		return nil, err
	}
	return mbox.ToCRLF(raw), nil
}

// BlockAccount records a rejected login in config.json so no further attempt
// is made until the user fixes the password.
func BlockAccount(cfg *config.File, name string) {
	if a := cfg.Find(name); a != nil {
		a.AuthBlocked = true
		cfg.Save()
	}
}

// SyncAccounts syncs every account (at most 3 in parallel), skipping blocked
// accounts and blocking any account whose login is rejected.
func (w *Workspace) SyncAccounts(ctx context.Context, cfg *config.File, only string, what What, logf func(string, ...any)) {
	var cfgMu sync.Mutex
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i := range cfg.Accounts {
		acct := cfg.Accounts[i]
		if only != "" && acct.Name != only {
			continue
		}
		if acct.AuthBlocked {
			logf("%s: SKIPPED, blocked after a failed login. Fix the password with: lumanet account unblock %s", acct.Name, acct.Name)
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			err := w.SyncAccount(ctx, acct, what, logf)
			switch {
			case IsAuthError(err):
				cfgMu.Lock()
				BlockAccount(cfg, acct.Name)
				cfgMu.Unlock()
				logf("%s: LOGIN REJECTED, account blocked to avoid a lockout. No further attempts until: lumanet account unblock %s", acct.Name, acct.Name)
			case err != nil:
				logf("%s: error: %v", acct.Name, err)
			default:
				logf("%s: done", acct.Name)
			}
		}()
	}
	wg.Wait()
}

// ConnectionResult is the outcome of TestConnection.
type ConnectionResult struct {
	IMAPOK     bool   `json:"imapOk"`
	IMAP       string `json:"imap"`
	DAVChecked bool   `json:"davChecked"`
	DAVOK      bool   `json:"davOk"`
	DAV        string `json:"dav"`
	// Rejected means a server refused the password. Do not test the same
	// password again: every attempt is a real LDAP bind.
	Rejected bool `json:"rejected"`
}

// TestConnection tries the account once. If IMAP rejects the password, the
// calendar and contacts server is not tried (same password, second failure).
func (w *Workspace) TestConnection(ctx context.Context, a config.Account, pw string) ConnectionResult {
	var res ConnectionResult
	c, err := w.Dial(a)
	if err != nil {
		res.IMAP = "Cannot connect to " + a.Host + ": " + err.Error()
	} else {
		defer c.Close()
		switch err := syncer.Login(c, a.Username, pw); {
		case err == nil:
			res.IMAPOK = true
			c.Logout().Wait()
		case IsAuthError(err):
			res.Rejected = true
			res.IMAP = "The server rejected the user name or password."
		default:
			res.IMAP = "Login failed: " + err.Error()
		}
	}
	if a.DAVURL == "" || res.Rejected {
		return res
	}
	res.DAVChecked = true
	cl, err := caldav.NewClient(dav.NewHTTPClient(a.Username, pw), a.DAVURL)
	if err == nil {
		_, err = cl.FindCurrentUserPrincipal(ctx)
	}
	switch {
	case err == nil:
		res.DAVOK = true
	case IsAuthError(err):
		res.Rejected = true
		res.DAV = "The calendar and contacts server rejected the user name or password."
	default:
		res.DAV = "Cannot use the calendar and contacts address: " + err.Error()
	}
	return res
}

// BackfillAttachments fills in the attachment status of already indexed
// messages for every account (a one-time job after an upgrade).
func (w *Workspace) BackfillAttachments(accounts []config.Account, logf func(string, ...any)) {
	for _, a := range accounts {
		if err := rebuild.BackfillAttachments(w.Mail, a.Name, w.Layout.Email(a.Name), logf); err != nil {
			logf("%s: attachment pass failed: %v", a.Name, err)
		}
	}
}
