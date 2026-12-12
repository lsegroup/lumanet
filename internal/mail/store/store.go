// SPDX-License-Identifier: Apache-2.0

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const schema = `
CREATE TABLE IF NOT EXISTS folders (
	account     TEXT NOT NULL,
	name        TEXT NOT NULL,
	uidvalidity INTEGER NOT NULL DEFAULT 0,
	last_uid    INTEGER NOT NULL DEFAULT 0,
	modseq      INTEGER NOT NULL DEFAULT 0,
	special     TEXT NOT NULL DEFAULT '',
	path        TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (account, name)
);
CREATE TABLE IF NOT EXISTS messages (
	id          INTEGER PRIMARY KEY,
	account     TEXT NOT NULL,
	folder      TEXT NOT NULL,
	uid         INTEGER NOT NULL,
	msgid       TEXT NOT NULL DEFAULT '',
	date        INTEGER NOT NULL,
	from_name   TEXT NOT NULL DEFAULT '',
	from_addr   TEXT NOT NULL DEFAULT '',
	from_domain TEXT NOT NULL DEFAULT '',
	to_addrs    TEXT NOT NULL DEFAULT '',
	subject     TEXT NOT NULL DEFAULT '',
	flags       TEXT NOT NULL DEFAULT '',
	size        INTEGER NOT NULL DEFAULT 0,
	mbox_offset INTEGER NOT NULL DEFAULT -1,
	mbox_len    INTEGER NOT NULL DEFAULT 0,
	hidden      INTEGER NOT NULL DEFAULT 0,
	has_attach  INTEGER NOT NULL DEFAULT -1,
	UNIQUE (account, folder, uid)
);
CREATE TABLE IF NOT EXISTS flag_queue (
	id       INTEGER PRIMARY KEY,
	account  TEXT NOT NULL,
	folder   TEXT NOT NULL,
	uid      INTEGER NOT NULL,
	flag     TEXT NOT NULL,
	add_flag INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_flag_queue_folder ON flag_queue (account, folder);
CREATE TABLE IF NOT EXISTS move_queue (
	id      INTEGER PRIMARY KEY,
	account TEXT NOT NULL,
	folder  TEXT NOT NULL,
	uid     INTEGER NOT NULL,
	kind    TEXT NOT NULL,
	dest    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_move_queue_folder ON move_queue (account, folder);
CREATE TABLE IF NOT EXISTS append_queue (
	id      INTEGER PRIMARY KEY,
	account TEXT NOT NULL,
	raw     BLOB NOT NULL,
	created INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_messages_domain ON messages (from_domain, date DESC);
CREATE INDEX IF NOT EXISTS idx_messages_addr ON messages (from_addr, date DESC);
CREATE INDEX IF NOT EXISTS idx_messages_date ON messages (date DESC);
CREATE VIRTUAL TABLE IF NOT EXISTS msg_fts USING fts5 (
	subject, from_name, from_addr, to_addrs,
	content = 'messages', content_rowid = 'id'
);
CREATE TRIGGER IF NOT EXISTS messages_ai AFTER INSERT ON messages BEGIN
	INSERT INTO msg_fts (rowid, subject, from_name, from_addr, to_addrs)
	VALUES (new.id, new.subject, new.from_name, new.from_addr, new.to_addrs);
END;
CREATE TRIGGER IF NOT EXISTS messages_ad AFTER DELETE ON messages BEGIN
	INSERT INTO msg_fts (msg_fts, rowid, subject, from_name, from_addr, to_addrs)
	VALUES ('delete', old.id, old.subject, old.from_name, old.from_addr, old.to_addrs);
END;
CREATE TRIGGER IF NOT EXISTS messages_au AFTER UPDATE ON messages BEGIN
	INSERT INTO msg_fts (msg_fts, rowid, subject, from_name, from_addr, to_addrs)
	VALUES ('delete', old.id, old.subject, old.from_name, old.from_addr, old.to_addrs);
	INSERT INTO msg_fts (rowid, subject, from_name, from_addr, to_addrs)
	VALUES (new.id, new.subject, new.from_name, new.from_addr, new.to_addrs);
END;
`

type Store struct{ db *sql.DB }

type Message struct {
	ID         int64
	Account    string
	Folder     string
	UID        uint32
	MessageID  string
	Date       time.Time
	FromName   string
	FromAddr   string
	FromDomain string
	To         string
	Subject    string
	Flags      string
	Size       int64
	HasAttach  int   // 1 has an attachment, 0 none, -1 not known yet
	MboxOffset int64 // byte range of the message in the folder's mbox file
	MboxLen    int64
}

func New(db *sql.DB) (*Store, error) {
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	if err := migrate(db); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

// migrate adds columns that older databases lack. It only ever adds columns, so
// the data of an existing index is never changed or lost.
func migrate(db *sql.DB) error {
	for _, m := range []struct{ table, column, ddl string }{
		{"messages", "hidden", "INTEGER NOT NULL DEFAULT 0"},
		{"messages", "has_attach", "INTEGER NOT NULL DEFAULT -1"}, // -1 unknown, 0 no, 1 yes
		{"folders", "modseq", "INTEGER NOT NULL DEFAULT 0"},
		{"folders", "special", "TEXT NOT NULL DEFAULT ''"},
		{"append_queue", "kind", "TEXT NOT NULL DEFAULT 'sent'"}, // sent | draft
	} {
		rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, m.table)
		if err != nil {
			return err
		}
		have := false
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil && n == m.column {
				have = true
			}
		}
		rows.Close()
		if !have {
			if _, err := db.Exec(`ALTER TABLE ` + m.table + ` ADD COLUMN ` + m.column + ` ` + m.ddl); err != nil {
				return fmt.Errorf("migrate %s.%s: %w", m.table, m.column, err)
			}
		}
	}
	return nil
}

func (s *Store) FolderState(account, folder string) (uidValidity, lastUID uint32, err error) {
	err = s.db.QueryRow(`SELECT uidvalidity, last_uid FROM folders WHERE account = ? AND name = ?`, account, folder).
		Scan(&uidValidity, &lastUID)
	if err == sql.ErrNoRows {
		return 0, 0, nil
	}
	return
}

// SetFolderState records sync progress; path is the mbox file relative to the
// account's email folder, slash-separated.
func (s *Store) SetFolderState(account, folder, path string, uidValidity, lastUID uint32) error {
	_, err := s.db.Exec(`INSERT INTO folders (account, name, uidvalidity, last_uid, path) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (account, name) DO UPDATE SET uidvalidity = excluded.uidvalidity, last_uid = excluded.last_uid, path = excluded.path`,
		account, folder, uidValidity, lastUID, path)
	return err
}

func (s *Store) FolderPath(account, folder string) (string, error) {
	var p string
	err := s.db.QueryRow(`SELECT path FROM folders WHERE account = ? AND name = ?`, account, folder).Scan(&p)
	return p, err
}

// ResetAccount drops the whole mail index of an account (the mbox files stay).
func (s *Store) ResetAccount(account string) error {
	if _, err := s.db.Exec(`DELETE FROM messages WHERE account = ?`, account); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM folders WHERE account = ?`, account)
	return err
}

func (s *Store) ResetFolder(account, folder string) error {
	if _, err := s.db.Exec(`DELETE FROM messages WHERE account = ? AND folder = ?`, account, folder); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM folders WHERE account = ? AND name = ?`, account, folder)
	return err
}

func (s *Store) UIDs(account, folder string) ([]uint32, error) {
	rows, err := s.db.Query(`SELECT uid FROM messages WHERE account = ? AND folder = ?`, account, folder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uint32
	for rows.Next() {
		var u uint32
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) DeleteUIDs(account, folder string, uids []uint32) error {
	const chunk = 500
	for i := 0; i < len(uids); i += chunk {
		part := uids[i:min(i+chunk, len(uids))]
		args := []any{account, folder}
		for _, u := range part {
			args = append(args, u)
		}
		q := `DELETE FROM messages WHERE account = ? AND folder = ? AND uid IN (?` + strings.Repeat(",?", len(part)-1) + `)`
		if _, err := s.db.Exec(q, args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Upsert(msgs []Message) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.Prepare(`INSERT INTO messages
		(account, folder, uid, msgid, date, from_name, from_addr, from_domain, to_addrs, subject, flags, size, mbox_offset, mbox_len, has_attach)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (account, folder, uid) DO UPDATE SET msgid = excluded.msgid, date = excluded.date,
			from_name = excluded.from_name, from_addr = excluded.from_addr, from_domain = excluded.from_domain,
			to_addrs = excluded.to_addrs, subject = excluded.subject, flags = excluded.flags, size = excluded.size,
			mbox_offset = excluded.mbox_offset, mbox_len = excluded.mbox_len,
			has_attach = CASE WHEN excluded.has_attach >= 0 THEN excluded.has_attach ELSE messages.has_attach END`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, m := range msgs {
		if _, err := st.Exec(m.Account, m.Folder, m.UID, m.MessageID, m.Date.Unix(), m.FromName,
			m.FromAddr, m.FromDomain, m.To, m.Subject, m.Flags, m.Size, m.MboxOffset, m.MboxLen, m.HasAttach); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type Query struct {
	Account    string
	Folder     string // substring of the folder name
	FolderName string // exact folder name
	From       string // substring of sender name or address
	FromDomain string // sender domain or any subdomain of it
	To         string
	Subject    string
	Text       string // full-text over subject, sender and recipients
	Limit      int
	Offset     int
	Sort       string // date (default), from, to, subject, size, attach, star, read, account, folder
	Asc        bool
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func ftsQuery(s string) string {
	var parts []string
	for _, f := range strings.Fields(s) {
		parts = append(parts, `"`+strings.ReplaceAll(f, `"`, `""`)+`"`)
	}
	return strings.Join(parts, " ")
}

func (s *Store) Search(q Query) ([]Message, error) {
	where := []string{"hidden = 0"}
	var args []any
	add := func(cond string, a ...any) {
		where = append(where, cond)
		args = append(args, a...)
	}
	contains := func(v string) string { return "%" + likeEscape(strings.ToLower(strings.TrimSpace(v))) + "%" }

	if q.Account != "" {
		add(`account = ?`, q.Account)
	}
	if q.Folder != "" {
		add(`lower(folder) LIKE ? ESCAPE '\'`, contains(q.Folder))
	}
	if q.FolderName != "" {
		add(`folder = ?`, q.FolderName)
	}
	if q.FromDomain != "" {
		d := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(q.FromDomain), "@"))
		add(`(from_domain = ? OR from_domain LIKE ? ESCAPE '\')`, d, "%."+likeEscape(d))
	}
	if q.From != "" {
		p := contains(q.From)
		add(`(from_addr LIKE ? ESCAPE '\' OR lower(from_name) LIKE ? ESCAPE '\')`, p, p)
	}
	if q.To != "" {
		add(`to_addrs LIKE ? ESCAPE '\'`, contains(q.To))
	}
	if q.Subject != "" {
		add(`lower(subject) LIKE ? ESCAPE '\'`, contains(q.Subject))
	}
	if q.Text != "" {
		add(`id IN (SELECT rowid FROM msg_fts WHERE msg_fts MATCH ?)`, ftsQuery(q.Text))
	}

	sqlText := `SELECT ` + messageColumns + ` FROM messages`
	if len(where) > 0 {
		sqlText += ` WHERE ` + strings.Join(where, ` AND `)
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 200
	}
	sqlText += ` ORDER BY ` + orderBy(q.Sort, q.Asc) + ` LIMIT ? OFFSET ?`
	args = append(args, limit, max(q.Offset, 0))

	rows, err := s.db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

const messageColumns = `id, account, folder, uid, msgid, date, from_name, from_addr, from_domain, to_addrs, subject, flags, size, mbox_offset, mbox_len, has_attach`

func scanMessage(r interface{ Scan(...any) error }) (Message, error) {
	var m Message
	var date int64
	err := r.Scan(&m.ID, &m.Account, &m.Folder, &m.UID, &m.MessageID, &date, &m.FromName,
		&m.FromAddr, &m.FromDomain, &m.To, &m.Subject, &m.Flags, &m.Size, &m.MboxOffset, &m.MboxLen, &m.HasAttach)
	m.Date = time.Unix(date, 0)
	return m, err
}

func (s *Store) Get(id int64) (Message, error) {
	return scanMessage(s.db.QueryRow(`SELECT `+messageColumns+` FROM messages WHERE id = ?`, id))
}

type AccountStat struct {
	Account  string
	Messages int
	Folders  int
}

func (s *Store) Stats() ([]AccountStat, error) {
	rows, err := s.db.Query(`SELECT account, count(*), count(DISTINCT folder) FROM messages WHERE hidden = 0 GROUP BY account ORDER BY account`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccountStat
	for rows.Next() {
		var a AccountStat
		if err := rows.Scan(&a.Account, &a.Messages, &a.Folders); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

type FolderInfo struct {
	Account string
	Name    string
	Path    string // mbox file relative to the account's email folder, slash-separated
	Special string // \Trash, \Archive, \Junk, \Sent when the server says so
	Total   int
	Unread  int
}

func (s *Store) Folders() ([]FolderInfo, error) {
	rows, err := s.db.Query(`SELECT f.account, f.name, f.path, f.special, count(m.id),
			coalesce(sum(CASE WHEN m.id IS NOT NULL AND instr(m.flags, '\Seen') = 0 THEN 1 ELSE 0 END), 0)
		FROM folders f LEFT JOIN messages m ON m.account = f.account AND m.folder = f.name AND m.hidden = 0
		GROUP BY f.account, f.name, f.path, f.special ORDER BY f.account, f.path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FolderInfo
	for rows.Next() {
		var f FolderInfo
		if err := rows.Scan(&f.Account, &f.Name, &f.Path, &f.Special, &f.Total, &f.Unread); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// PendingAppend is a sent message waiting to be saved to the server's Sent folder.
type PendingAppend struct {
	ID      int64
	Kind    string // "sent" or "draft": which server folder it goes to
	Raw     []byte
	Created time.Time
}

func (s *Store) QueueAppend(account string, raw []byte) error {
	return s.QueueAppendKind(account, "sent", raw)
}

// QueueAppendKind queues a message for the server's Sent ("sent") or Drafts ("draft") folder.
func (s *Store) QueueAppendKind(account, kind string, raw []byte) error {
	_, err := s.db.Exec(`INSERT INTO append_queue (account, kind, raw, created) VALUES (?, ?, ?, ?)`, account, kind, raw, time.Now().Unix())
	return err
}

func (s *Store) PendingAppends(account string) ([]PendingAppend, error) {
	rows, err := s.db.Query(`SELECT id, kind, raw, created FROM append_queue WHERE account = ? ORDER BY id`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingAppend
	for rows.Next() {
		var p PendingAppend
		var created int64
		if err := rows.Scan(&p.ID, &p.Kind, &p.Raw, &created); err != nil {
			return nil, err
		}
		p.Created = time.Unix(created, 0)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAppend(id int64) error {
	_, err := s.db.Exec(`DELETE FROM append_queue WHERE id = ?`, id)
	return err
}

// NormFlags sorts and de-duplicates a space-separated flag list so two lists
// can be compared.
func NormFlags(flags string) string {
	f := strings.Fields(flags)
	slices.Sort(f)
	return strings.Join(slices.Compact(f), " ")
}

func withFlag(flags, flag string, on bool) string {
	var out []string
	for _, f := range strings.Fields(flags) {
		if !strings.EqualFold(f, flag) {
			out = append(out, f)
		}
	}
	if on {
		out = append(out, flag)
	}
	return NormFlags(strings.Join(out, " "))
}

// SetFlag changes a flag (such as \Seen) on a message at once and queues the
// change for the server, which receives it at the next sync. Opposite changes
// queued earlier for the same message cancel out.
func (s *Store) SetFlag(id int64, flag string, on bool) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var account, folder, flags string
	var uid uint32
	if err := tx.QueryRow(`SELECT account, folder, uid, flags FROM messages WHERE id = ?`, id).Scan(&account, &folder, &uid, &flags); err != nil {
		return "", err
	}
	now := withFlag(flags, flag, on)
	if NormFlags(flags) == now {
		return flags, nil
	}
	if _, err := tx.Exec(`UPDATE messages SET flags = ? WHERE id = ?`, now, id); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`DELETE FROM flag_queue WHERE account = ? AND folder = ? AND uid = ? AND flag = ?`, account, folder, uid, flag); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`INSERT INTO flag_queue (account, folder, uid, flag, add_flag) VALUES (?, ?, ?, ?, ?)`, account, folder, uid, flag, on); err != nil {
		return "", err
	}
	return now, tx.Commit()
}

type FlagOp struct {
	ID   int64
	UID  uint32
	Flag string
	Add  bool
}

func (s *Store) PendingFlags(account, folder string) ([]FlagOp, error) {
	rows, err := s.db.Query(`SELECT id, uid, flag, add_flag FROM flag_queue WHERE account = ? AND folder = ? ORDER BY id`, account, folder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FlagOp
	for rows.Next() {
		var o FlagOp
		if err := rows.Scan(&o.ID, &o.UID, &o.Flag, &o.Add); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) DeleteFlagOps(ids []int64) error {
	for _, id := range ids {
		if _, err := s.db.Exec(`DELETE FROM flag_queue WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ClearFlagOps(account, folder string) error {
	_, err := s.db.Exec(`DELETE FROM flag_queue WHERE account = ? AND folder = ?`, account, folder)
	return err
}

func (s *Store) FlagsByUID(account, folder string) (map[uint32]string, error) {
	rows, err := s.db.Query(`SELECT uid, flags FROM messages WHERE account = ? AND folder = ?`, account, folder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32]string{}
	for rows.Next() {
		var uid uint32
		var f string
		if err := rows.Scan(&uid, &f); err != nil {
			return nil, err
		}
		out[uid] = f
	}
	return out, rows.Err()
}

func (s *Store) UpdateFlags(account, folder string, flags map[uint32]string) error {
	if len(flags) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for uid, f := range flags {
		if _, err := tx.Exec(`UPDATE messages SET flags = ? WHERE account = ? AND folder = ? AND uid = ?`, f, account, folder, uid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) FolderModSeq(account, folder string) (uint64, error) {
	var m uint64
	err := s.db.QueryRow(`SELECT modseq FROM folders WHERE account = ? AND name = ?`, account, folder).Scan(&m)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return m, err
}

func (s *Store) SetFolderModSeq(account, folder string, modseq uint64) error {
	_, err := s.db.Exec(`UPDATE folders SET modseq = ? WHERE account = ? AND name = ?`, modseq, account, folder)
	return err
}

var (
	ErrNoSpecialFolder = errors.New("no such folder on the server")
	ErrNeedConfirm     = errors.New("this message is already in the Trash; deleting it again removes it permanently")
	ErrAlreadyThere    = errors.New("the message is already in that folder")
	ErrNoSuchFolder    = errors.New("that folder does not exist in this account")
)

var specialAttr = map[string]string{"trash": `\Trash`, "archive": `\Archive`, "junk": `\Junk`, "sent": `\Sent`}

var specialNames = map[string][]string{
	"trash":   {"trash", "deleted items", "deleted messages", "inbox.trash", "bin"},
	"archive": {"archive", "archives", "all mail", "inbox.archive"},
	"junk":    {"junk", "spam", "junk e-mail", "inbox.junk"},
	"sent":    {"sent", "sent items", "sent messages", "inbox.sent"},
	"inbox":   {"inbox"},
}

// SetFolderSpecial remembers the special-use role the server gave a folder.
func (s *Store) SetFolderSpecial(account, folder, special string) error {
	_, err := s.db.Exec(`UPDATE folders SET special = ? WHERE account = ? AND name = ?`, special, account, folder)
	return err
}

// SpecialFolder finds the account's Trash, Archive, Junk or Sent folder: by the
// server's special-use flag, else by the usual names. It returns "" if none.
func (s *Store) SpecialFolder(account, kind string) string {
	rows, err := s.db.Query(`SELECT name, special FROM folders WHERE account = ?`, account)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name, special string
		if rows.Scan(&name, &special) != nil {
			continue
		}
		if attr := specialAttr[kind]; attr != "" && special == attr {
			return name
		}
		names = append(names, name)
	}
	for _, want := range specialNames[kind] {
		for _, n := range names {
			if strings.ToLower(n) == want {
				return n
			}
		}
	}
	if kind == "archive" { // "Archive/2026" implies the Archive folder exists
		for _, n := range names {
			if i := strings.IndexAny(n, "/."); i > 0 && strings.ToLower(n[:i]) == "archive" {
				return n[:i]
			}
		}
	}
	return ""
}

// QueueMove deletes (to Trash) or archives a message. It disappears from the
// lists at once and the server is told at the next sync. A message that is
// already in the Trash is removed for good, only with confirmPurge.
// It returns what will happen ("trash", "archive" or "purge") and the target.
func (s *Store) QueueMove(id int64, kind string, confirmPurge bool) (action, dest string, err error) {
	if kind != "trash" && kind != "archive" && kind != "junk" {
		return "", "", fmt.Errorf("unknown action %q", kind)
	}
	var account, folder string
	var uid uint32
	if err := s.db.QueryRow(`SELECT account, folder, uid FROM messages WHERE id = ? AND hidden = 0`, id).Scan(&account, &folder, &uid); err != nil {
		return "", "", err
	}
	lookup := kind
	action = kind
	if kind == "junk" { // a message already in Junk goes back to the Inbox
		if junk := s.SpecialFolder(account, "junk"); junk != "" && junk == folder {
			lookup, action = "inbox", "notjunk"
		}
	}
	dest = s.SpecialFolder(account, lookup)
	if lookup == "inbox" && dest == "" {
		dest = "INBOX"
	}
	switch {
	case kind == "trash" && dest != "" && dest == folder:
		if !confirmPurge {
			return "", "", ErrNeedConfirm
		}
		action, dest = "purge", ""
	case dest == "":
		return "", "", fmt.Errorf("%w: no %s folder was found for this account (sync first)", ErrNoSpecialFolder, lookup)
	case dest == folder:
		return "", "", ErrAlreadyThere
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO move_queue (account, folder, uid, kind, dest) VALUES (?, ?, ?, ?, ?)`, account, folder, uid, action, dest); err != nil {
		return "", "", err
	}
	if _, err := tx.Exec(`UPDATE messages SET hidden = 1 WHERE id = ?`, id); err != nil {
		return "", "", err
	}
	return action, dest, tx.Commit()
}

// QueueTransfer moves (kind "move") or copies (kind "copy") a message to another folder of the same account. A moved
// message disappears from its folder at once; a copy stays. The server is told at the next sync, and the copy shows up
// in the target folder after it.
func (s *Store) QueueTransfer(id int64, kind, dest string) error {
	if kind != "move" && kind != "copy" {
		return fmt.Errorf("unknown action %q", kind)
	}
	var account, folder string
	var uid uint32
	if err := s.db.QueryRow(`SELECT account, folder, uid FROM messages WHERE id = ? AND hidden = 0`, id).Scan(&account, &folder, &uid); err != nil {
		return err
	}
	var one int
	if err := s.db.QueryRow(`SELECT 1 FROM folders WHERE account = ? AND name = ?`, account, dest).Scan(&one); err != nil {
		return ErrNoSuchFolder
	}
	if dest == folder {
		return ErrAlreadyThere
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO move_queue (account, folder, uid, kind, dest) VALUES (?, ?, ?, ?, ?)`, account, folder, uid, kind, dest); err != nil {
		return err
	}
	if kind == "move" {
		if _, err := tx.Exec(`UPDATE messages SET hidden = 1 WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// EmptyFolder queues the permanent removal of every message in a folder and hides them at once. It returns how many.
// The caller decides which folders may be emptied (Trash and Junk).
func (s *Store) EmptyFolder(account, folder string) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO move_queue (account, folder, uid, kind, dest)
		SELECT account, folder, uid, 'purge', '' FROM messages WHERE account = ? AND folder = ? AND hidden = 0`, account, folder)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if _, err := tx.Exec(`UPDATE messages SET hidden = 1 WHERE account = ? AND folder = ? AND hidden = 0`, account, folder); err != nil {
		return 0, err
	}
	return int(n), tx.Commit()
}

type MoveOp struct {
	ID   int64
	UID  uint32
	Kind string
	Dest string
}

func (s *Store) PendingMoves(account, folder string) ([]MoveOp, error) {
	rows, err := s.db.Query(`SELECT id, uid, kind, dest FROM move_queue WHERE account = ? AND folder = ? ORDER BY id`, account, folder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MoveOp
	for rows.Next() {
		var o MoveOp
		if err := rows.Scan(&o.ID, &o.UID, &o.Kind, &o.Dest); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) DeleteMoveOps(ids []int64) error {
	for _, id := range ids {
		if _, err := s.db.Exec(`DELETE FROM move_queue WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ClearMoveOps(account, folder string) error {
	_, err := s.db.Exec(`DELETE FROM move_queue WHERE account = ? AND folder = ?`, account, folder)
	return err
}

// ReapplyHidden hides again the messages with a pending move after the index
// was rebuilt from the mbox files.
func (s *Store) ReapplyHidden(account string) error {
	_, err := s.db.Exec(`UPDATE messages SET hidden = 1 WHERE account = ? AND EXISTS (
		SELECT 1 FROM move_queue q WHERE q.account = messages.account AND q.folder = messages.folder AND q.uid = messages.uid AND q.kind <> 'copy')`, account)
	return err
}

// PendingChanges counts what still has to reach the server for an account.
func (s *Store) PendingChanges(account string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT (SELECT count(*) FROM move_queue WHERE account = ?) + (SELECT count(*) FROM flag_queue WHERE account = ?) + (SELECT count(*) FROM append_queue WHERE account = ?)`,
		account, account, account).Scan(&n)
	return n, err
}

type Correspondent struct {
	Name  string
	Addr  string
	Count int
}

// Correspondents returns the senders whose name or address contains q, the
// most frequent first. It is the source of "people you write to" suggestions.
func (s *Store) Correspondents(q string, limit int) ([]Correspondent, error) {
	p := "%" + likeEscape(strings.ToLower(strings.TrimSpace(q))) + "%"
	rows, err := s.db.Query(`SELECT max(from_name), from_addr, count(*) AS n FROM messages
		WHERE hidden = 0 AND from_addr <> '' AND (from_addr LIKE ? ESCAPE '\' OR lower(from_name) LIKE ? ESCAPE '\')
		GROUP BY from_addr ORDER BY n DESC, from_addr LIMIT ?`, p, p, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Correspondent
	for rows.Next() {
		var c Correspondent
		if err := rows.Scan(&c.Name, &c.Addr, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// orderBy maps a sort name to SQL. Only these fixed expressions are ever used.
func orderBy(sort string, asc bool) string {
	expr := map[string]string{
		"date":    "date",
		"from":    "lower(from_name || from_addr)",
		"to":      "to_addrs",
		"subject": "lower(subject)",
		"size":    "size",
		"attach":  "has_attach",
		"star":    "(instr(flags, '\\Flagged') > 0)",
		"read":    "(instr(flags, '\\Seen') = 0)",
		"account": "account",
		"folder":  "lower(folder)",
	}[sort]
	if expr == "" {
		expr, asc = "date", false
	}
	dir := "DESC"
	if asc {
		dir = "ASC"
	}
	if expr == "date" {
		return "date " + dir + ", id " + dir
	}
	return expr + " " + dir + ", date DESC, id DESC" // ties: newest first
}

// PendingAttachInfo counts the messages whose attachment status is not known yet.
func (s *Store) PendingAttachInfo(account string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM messages WHERE account = ? AND has_attach = -1`, account).Scan(&n)
	return n, err
}

// SetAttach records the attachment status of messages in one folder.
func (s *Store) SetAttach(account, folder string, status map[uint32]bool) error {
	if len(status) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for uid, has := range status {
		v := 0
		if has {
			v = 1
		}
		if _, err := tx.Exec(`UPDATE messages SET has_attach = ? WHERE account = ? AND folder = ? AND uid = ?`, v, account, folder, uid); err != nil {
			return err
		}
	}
	return tx.Commit()
}
