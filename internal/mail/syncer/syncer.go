// SPDX-License-Identifier: Apache-2.0

package syncer

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"lse.group/lumanet/internal/auth"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/layout"
	"lse.group/lumanet/internal/mail/mbox"
	"lse.group/lumanet/internal/mail/mimeutil"
	"lse.group/lumanet/internal/mail/store"
)

// ErrAuth means the server rejected the credentials. Callers must not retry:
// repeated failed binds lock the LDAP account.
var ErrAuth = auth.ErrRejected

const (
	metaChunk      = 500      // messages per metadata request
	bodyBatchBytes = 16 << 20 // upper bound of message bytes held in memory per body request
	bodyBatchCount = 100
)

type Logf func(format string, args ...any)

// Connect opens a TLS IMAP connection (implicit TLS, normally port 993).
func Connect(acct config.Account) (*imapclient.Client, error) {
	addr := net.JoinHostPort(acct.Host, strconv.Itoa(acct.Port))
	return imapclient.DialTLS(addr, &imapclient.Options{
		TLSConfig: &tls.Config{ServerName: acct.Host, MinVersion: tls.VersionTLS12},
	})
}

func isTransient(err error) bool { return IsTransient(err) }

// IsTransient reports whether err is a lost or timed-out connection (worth a
// reconnect) rather than a refusal by the server.
func IsTransient(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if errors.Is(err, context.Canceled) {
		return false // the user stopped the sync
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"eof", "connection reset", "broken pipe", "use of closed network connection", "i/o timeout", "connection closed"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// Login makes exactly one login attempt. Anything the server answers with
// is reported as ErrAuth so the caller blocks the account.
func Login(c *imapclient.Client, username, password string) error {
	err := c.Login(username, password).Wait()
	if err == nil {
		return nil
	}
	if isTransient(err) {
		return err
	}
	return fmt.Errorf("%w: %v", ErrAuth, err)
}

// SyncAll downloads every selectable folder of an already logged-in
// connection into mbox files under emailDir and indexes them. Commands are
// strictly sequential on the single connection.
func SyncAll(ctx context.Context, c *imapclient.Client, account, emailDir string, st *store.Store, logf Logf) error {
	// Ask after login: many servers only list MOVE, UIDPLUS or CONDSTORE once authenticated.
	caps, err := c.Capability().Wait()
	if err != nil {
		return fmt.Errorf("capabilities: %w", err)
	}
	boxes, err := c.List("", "*", &imap.ListOptions{}).Collect()
	if err != nil {
		return fmt.Errorf("list folders: %w", err)
	}
	if err := appendQueued(c, account, boxes, st, logf); err != nil {
		return fmt.Errorf("save sent mail to the server: %w", err)
	}
	sortBoxes(boxes)
	for _, b := range boxes {
		if slices.Contains(b.Attrs, imap.MailboxAttrNoSelect) || slices.Contains(b.Attrs, imap.MailboxAttrNonExistent) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		path := layout.MailboxPath(emailDir, b.Mailbox, b.Delim)
		if err := syncFolder(ctx, c, caps, account, b.Mailbox, emailDir, path, specialRole(b.Attrs), st, logf); err != nil {
			return fmt.Errorf("folder %q: %w", b.Mailbox, err)
		}
	}
	return nil
}

func syncFolder(ctx context.Context, c *imapclient.Client, caps imap.CapSet, account, folder, emailDir, path, special string, st *store.Store, logf Logf) error {
	rel, err := filepath.Rel(emailDir, path)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)

	ops, err := st.PendingFlags(account, folder)
	if err != nil {
		return err
	}
	moves, err := st.PendingMoves(account, folder)
	if err != nil {
		return err
	}
	_, condstore := caps[imap.CapCondStore]
	sel, err := c.Select(folder, &imap.SelectOptions{ReadOnly: len(ops) == 0 && len(moves) == 0, CondStore: condstore}).Wait()
	if err != nil {
		return err
	}
	uidValidity, lastUID, err := st.FolderState(account, folder)
	if err != nil {
		return err
	}
	if uidValidity != 0 && uidValidity != sel.UIDValidity {
		logf("%s/%s: UIDVALIDITY changed, redownloading", account, folder)
		if err := st.ResetFolder(account, folder); err != nil {
			return err
		}
		if err := st.ClearFlagOps(account, folder); err != nil {
			return err
		}
		if err := st.ClearMoveOps(account, folder); err != nil {
			return err
		}
		if err := removeFile(path); err != nil {
			return err
		}
		lastUID, ops, moves = 0, nil, nil
	}
	if len(ops) > 0 {
		if err := pushFlags(c, ops, st); err != nil {
			return fmt.Errorf("write read/star changes to the server: %w", err)
		}
		logf("%s/%s: sent %d read/star change(s) to the server", account, folder, len(ops))
	}
	if len(moves) > 0 {
		if err := pushMoves(c, caps, account, folder, moves, st); err != nil {
			return fmt.Errorf("apply delete/archive on the server: %w", err)
		}
		logf("%s/%s: applied %d delete/archive change(s) on the server", account, folder, len(moves))
	}

	var serverUIDs []imap.UID
	if sel.NumMessages > 0 {
		res, err := c.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
		if err != nil {
			return err
		}
		serverUIDs = res.AllUIDs()
	}

	stored, err := st.UIDs(account, folder)
	if err != nil {
		return err
	}
	have := make(map[uint32]bool, len(stored))
	for _, u := range stored {
		have[u] = true
	}
	onServer := make(map[uint32]bool, len(serverUIDs))
	var fresh []imap.UID
	for _, u := range serverUIDs {
		onServer[uint32(u)] = true
		if !have[uint32(u)] { // not downloaded yet: also fills gaps left by an interrupted run
			fresh = append(fresh, u)
		}
	}
	var gone []uint32
	for _, u := range stored {
		if !onServer[u] {
			gone = append(gone, u)
		}
	}
	// Expunged messages leave the index at once; their bytes stay in the mbox
	// file until it is compacted.
	if err := st.DeleteUIDs(account, folder, gone); err != nil {
		return err
	}
	if len(stored) > len(gone) {
		if err := refreshFlags(c, account, folder, sel, condstore, st); err != nil {
			return fmt.Errorf("refresh flags: %w", err)
		}
	}

	slices.SortFunc(fresh, func(a, b imap.UID) int { return int(b) - int(a) }) // newest first
	done := 0
	for i := 0; i < len(fresh); i += metaChunk {
		if err := ctx.Err(); err != nil {
			return err
		}
		part := fresh[i:min(i+metaChunk, len(fresh))]
		var set imap.UIDSet
		set.AddNum(part...)
		metas, err := c.Fetch(set, &imap.FetchOptions{
			UID: true, Envelope: true, Flags: true, InternalDate: true, RFC822Size: true,
		}).Collect()
		if err != nil {
			return err
		}
		slices.SortFunc(metas, func(a, b *imapclient.FetchMessageBuffer) int { return int(b.UID) - int(a.UID) })

		for _, batch := range batches(metas) {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := downloadBatch(c, account, folder, path, sel.UIDValidity, batch, st); err != nil {
				return err
			}
			if err := st.SetFolderState(account, folder, rel, sel.UIDValidity, max(lastUID, uint32(batch[0].UID))); err != nil {
				return err
			}
			done += len(batch)
			logf("%s/%s: downloaded %d/%d new", account, folder, done, len(fresh))
		}
	}
	if err := st.SetFolderState(account, folder, rel, sel.UIDValidity, max(lastUID, maxUID(serverUIDs))); err != nil {
		return err
	}
	if err := st.SetFolderSpecial(account, folder, special); err != nil {
		return err
	}
	if sel.HighestModSeq > 0 {
		return st.SetFolderModSeq(account, folder, sel.HighestModSeq)
	}
	return nil
}

func specialRole(attrs []imap.MailboxAttr) string {
	for _, a := range attrs {
		switch a {
		case imap.MailboxAttrTrash, imap.MailboxAttrArchive, imap.MailboxAttrJunk, imap.MailboxAttrSent:
			return string(a)
		}
	}
	return ""
}

// pushMoves carries out queued deletes (to Trash, or for good from Trash) and
// archives. It uses MOVE when the server has it, otherwise COPY followed by a
// UID-limited EXPUNGE; without UIDPLUS it refuses rather than risk expunging
// messages other clients flagged as deleted.
func pushMoves(c *imapclient.Client, caps imap.CapSet, account, folder string, ops []store.MoveOp, st *store.Store) error {
	_, hasMove := caps[imap.CapMove]
	_, hasUIDPlus := caps[imap.CapUIDPlus]
	type key struct{ kind, dest string }
	groups := map[key][]store.MoveOp{}
	for _, o := range ops {
		groups[key{o.Kind, o.Dest}] = append(groups[key{o.Kind, o.Dest}], o)
	}
	expunge := func(set imap.UIDSet) error {
		if !hasUIDPlus {
			return errors.New("the server cannot remove single messages (no UIDPLUS)")
		}
		if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
			return err
		}
		return c.UIDExpunge(set).Close()
	}
	// copies first: a message that is copied and then deleted before the next sync must still be there to copy
	keys := make([]key, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	slices.SortStableFunc(keys, func(a, b key) int {
		if (a.kind == "copy") != (b.kind == "copy") {
			if a.kind == "copy" {
				return -1
			}
			return 1
		}
		return 0
	})
	for _, k := range keys {
		list := groups[k]
		var set imap.UIDSet
		var ids []int64
		var uids []uint32
		for _, o := range list {
			set.AddNum(imap.UID(o.UID))
			ids = append(ids, o.ID)
			uids = append(uids, o.UID)
		}
		var err error
		switch {
		case k.kind == "copy":
			_, err = c.Copy(set, k.dest).Wait()
		case k.kind == "purge":
			err = expunge(set)
		case hasMove:
			_, err = c.Move(set, k.dest).Wait()
		default:
			if _, err = c.Copy(set, k.dest).Wait(); err == nil {
				err = expunge(set)
			}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", k.kind, err)
		}
		if err := st.DeleteMoveOps(ids); err != nil {
			return err
		}
		if k.kind == "copy" {
			continue // the original stays where it is
		}
		if err := st.DeleteUIDs(account, folder, uids); err != nil {
			return err
		}
	}
	return nil
}

// pushFlags writes queued read/star changes to the server (one STORE per
// flag and direction) and drops them from the queue once the server has them.
func pushFlags(c *imapclient.Client, ops []store.FlagOp, st *store.Store) error {
	type key struct {
		flag string
		add  bool
	}
	groups := map[key][]store.FlagOp{}
	for _, o := range ops {
		k := key{o.Flag, o.Add}
		groups[k] = append(groups[k], o)
	}
	for k, list := range groups {
		var set imap.UIDSet
		var ids []int64
		for _, o := range list {
			set.AddNum(imap.UID(o.UID))
			ids = append(ids, o.ID)
		}
		op := imap.StoreFlagsDel
		if k.add {
			op = imap.StoreFlagsAdd
		}
		cmd := c.Store(set, &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{imap.Flag(k.flag)}}, nil)
		if err := cmd.Close(); err != nil {
			return err
		}
		if err := st.DeleteFlagOps(ids); err != nil {
			return err
		}
	}
	return nil
}

// refreshFlags pulls flag changes made elsewhere (webmail, phone) into the
// index. With CONDSTORE only the messages changed since the last sync are
// transferred, and nothing at all if the mailbox did not change.
func refreshFlags(c *imapclient.Client, account, folder string, sel *imap.SelectData, condstore bool, st *store.Store) error {
	prev, err := st.FolderModSeq(account, folder)
	if err != nil {
		return err
	}
	if condstore && sel.HighestModSeq > 0 && prev == sel.HighestModSeq {
		return nil
	}
	var all imap.UIDSet
	all.AddRange(1, 0)
	opts := &imap.FetchOptions{UID: true, Flags: true}
	if condstore && prev > 0 {
		opts.ModSeq, opts.ChangedSince = true, prev
	}
	bufs, err := c.Fetch(all, opts).Collect()
	if err != nil {
		return err
	}
	current, err := st.FlagsByUID(account, folder)
	if err != nil {
		return err
	}
	changed := map[uint32]string{}
	for _, b := range bufs {
		var parts []string
		for _, f := range b.Flags {
			parts = append(parts, string(f))
		}
		now := store.NormFlags(strings.Join(parts, " "))
		if old, ok := current[uint32(b.UID)]; ok && store.NormFlags(old) != now {
			changed[uint32(b.UID)] = now
		}
	}
	return st.UpdateFlags(account, folder, changed)
}

func batches(metas []*imapclient.FetchMessageBuffer) [][]*imapclient.FetchMessageBuffer {
	var out [][]*imapclient.FetchMessageBuffer
	var cur []*imapclient.FetchMessageBuffer
	var size int64
	for _, m := range metas {
		if len(cur) > 0 && (size+m.RFC822Size > bodyBatchBytes || len(cur) >= bodyBatchCount) {
			out = append(out, cur)
			cur, size = nil, 0
		}
		cur = append(cur, m)
		size += m.RFC822Size
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

func downloadBatch(c *imapclient.Client, account, folder, path string, uidValidity uint32, batch []*imapclient.FetchMessageBuffer, st *store.Store) error {
	var set imap.UIDSet
	for _, m := range batch {
		set.AddNum(m.UID)
	}
	section := &imap.FetchItemBodySection{Peek: true}
	bodies, err := c.Fetch(set, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}}).Collect()
	if err != nil {
		return err
	}
	byUID := make(map[imap.UID][]byte, len(bodies))
	for _, b := range bodies {
		byUID[b.UID] = b.FindBodySection(section)
	}

	var entries []mbox.Entry
	var msgs []store.Message
	for _, m := range batch {
		raw, ok := byUID[m.UID]
		if !ok || raw == nil {
			continue // vanished between the two requests
		}
		sm := toMessage(account, folder, m)
		sm.HasAttach = 0
		if mimeutil.HasAttachment(raw) {
			sm.HasAttach = 1
		}
		entries = append(entries, mbox.Entry{
			Message:  raw,
			Received: m.InternalDate,
			Headers: []mbox.Header{
				{Name: "X-Lumanet-Folder", Value: url.PathEscape(folder)},
				{Name: "X-Lumanet-UIDValidity", Value: strconv.FormatUint(uint64(uidValidity), 10)},
				{Name: "X-Lumanet-UID", Value: strconv.FormatUint(uint64(m.UID), 10)},
				{Name: "X-Lumanet-Flags", Value: sm.Flags},
			},
		})
		msgs = append(msgs, sm)
	}
	locs, err := mbox.Append(path, entries)
	if err != nil {
		return err
	}
	for i := range msgs {
		msgs[i].MboxOffset, msgs[i].MboxLen = locs[i].Offset, locs[i].Length
	}
	return st.Upsert(msgs)
}

func maxUID(uids []imap.UID) uint32 {
	var m uint32
	for _, u := range uids {
		m = max(m, uint32(u))
	}
	return m
}

func toMessage(account, folder string, b *imapclient.FetchMessageBuffer) store.Message {
	m := store.Message{
		Account: account,
		Folder:  folder,
		UID:     uint32(b.UID),
		Date:    b.InternalDate,
		Size:    b.RFC822Size,
	}
	var flags []string
	for _, f := range b.Flags {
		flags = append(flags, string(f))
	}
	m.Flags = strings.Join(flags, " ")

	if env := b.Envelope; env != nil {
		m.MessageID = env.MessageID
		m.Subject = env.Subject
		if !env.Date.IsZero() {
			m.Date = env.Date
		}
		if len(env.From) > 0 {
			f := env.From[0]
			m.FromName = f.Name
			m.FromAddr = strings.ToLower(f.Addr())
			m.FromDomain = strings.ToLower(f.Host)
		}
		var to []string
		for _, a := range slices.Concat(env.To, env.Cc) {
			to = append(to, strings.ToLower(a.Addr()))
			if a.Name != "" {
				to = append(to, strings.ToLower(a.Name))
			}
		}
		m.To = strings.Join(to, " ")
	}
	return m
}

func findSent(boxes []*imap.ListData) string {
	return findBox(boxes, imap.MailboxAttrSent, "sent", "sent items", "sent messages", "inbox.sent")
}

func findDrafts(boxes []*imap.ListData) string {
	return findBox(boxes, imap.MailboxAttrDrafts, "drafts", "draft", "inbox.drafts")
}

func findBox(boxes []*imap.ListData, attr imap.MailboxAttr, names ...string) string {
	for _, b := range boxes {
		if slices.Contains(b.Attrs, attr) {
			return b.Mailbox
		}
	}
	for _, want := range names {
		for _, b := range boxes {
			if strings.ToLower(b.Mailbox) == want {
				return b.Mailbox
			}
		}
	}
	return ""
}

// appendQueued uploads messages written in lumanet to the server: sent ones to
// the Sent folder (an SMTP submission server does not keep a copy) and drafts
// to the Drafts folder. The normal download that follows brings them into the
// local mbox, so they are stored once.
func appendQueued(c *imapclient.Client, account string, boxes []*imap.ListData, st *store.Store, logf Logf) error {
	items, err := st.PendingAppends(account)
	if err != nil || len(items) == 0 {
		return err
	}
	sent, drafts := findSent(boxes), findDrafts(boxes)
	saved := map[string]int{}
	for _, it := range items {
		dest, flags := sent, []imap.Flag{imap.FlagSeen}
		if it.Kind == "draft" {
			dest, flags = drafts, []imap.Flag{imap.FlagSeen, imap.FlagDraft}
		}
		if dest == "" {
			logf("%s: no folder for a %s message found on the server, it stays queued", account, it.Kind)
			continue
		}
		cmd := c.Append(dest, int64(len(it.Raw)), &imap.AppendOptions{Flags: flags, Time: it.Created})
		if _, err := cmd.Write(it.Raw); err != nil {
			return err
		}
		if err := cmd.Close(); err != nil {
			return err
		}
		if _, err := cmd.Wait(); err != nil {
			return err
		}
		if err := st.DeleteAppend(it.ID); err != nil {
			return err
		}
		saved[it.Kind]++
	}
	if saved["sent"] > 0 {
		logf("%s: saved %d sent message(s) to %q", account, saved["sent"], sent)
	}
	if saved["draft"] > 0 {
		logf("%s: saved %d draft(s) to %q", account, saved["draft"], drafts)
	}
	return nil
}

// boxRank orders folders for downloading: what people read first comes first.
func boxRank(b *imap.ListData) int {
	switch {
	case strings.EqualFold(b.Mailbox, "INBOX"):
		return 0
	case slices.Contains(b.Attrs, imap.MailboxAttrSent):
		return 1
	case slices.Contains(b.Attrs, imap.MailboxAttrDrafts):
		return 2
	case slices.Contains(b.Attrs, imap.MailboxAttrTrash):
		return 3
	case slices.Contains(b.Attrs, imap.MailboxAttrJunk):
		return 4
	case slices.Contains(b.Attrs, imap.MailboxAttrArchive):
		return 5
	}
	switch strings.ToLower(b.Mailbox) {
	case "sent", "sent items", "sent messages":
		return 1
	case "drafts":
		return 2
	case "trash", "deleted items":
		return 3
	case "junk", "spam":
		return 4
	}
	return 10
}

func sortBoxes(boxes []*imap.ListData) {
	slices.SortStableFunc(boxes, func(a, b *imap.ListData) int { return boxRank(a) - boxRank(b) })
}
