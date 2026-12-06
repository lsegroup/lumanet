// SPDX-License-Identifier: Apache-2.0

package contacts

import (
	"database/sql"
	"strings"

	"lse.group/lumanet/internal/filestore"
)

const schema = `
CREATE TABLE IF NOT EXISTS ab_books (
	account    TEXT NOT NULL,
	href       TEXT NOT NULL,
	name       TEXT NOT NULL DEFAULT '',
	sync_token TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (account, href)
);
CREATE TABLE IF NOT EXISTS ab_contacts (
	id      INTEGER PRIMARY KEY,
	account TEXT NOT NULL,
	book    TEXT NOT NULL,
	href    TEXT NOT NULL,
	etag    TEXT NOT NULL DEFAULT '',
	uid     TEXT NOT NULL DEFAULT '',
	fn      TEXT NOT NULL DEFAULT '',
	org     TEXT NOT NULL DEFAULT '',
	emails  TEXT NOT NULL DEFAULT '',
	phones  TEXT NOT NULL DEFAULT '',
	raw     TEXT NOT NULL,
	file    TEXT NOT NULL DEFAULT '',
	UNIQUE (account, href)
);
CREATE INDEX IF NOT EXISTS idx_ab_contacts_book ON ab_contacts (account, book);
`

// Store indexes contacts in SQLite. When a root is set (SetRoot), every
// contact is also kept as a .vcf file there, and those files are the source
// of truth.
type Store struct {
	db   *sql.DB
	root func(account string) string
}

func New(db *sql.DB) (*Store, error) {
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

// SetRoot sets the addressbook folder of an account, e.g. ~/.lumanet/<account>/addressbook.
func (s *Store) SetRoot(f func(account string) string) { s.root = f }

type Book struct {
	Account   string
	Href      string
	Name      string
	SyncToken string
}

// Contact keeps the search fields plus the full vCard so nothing is lost on
// round-trips. Emails and Phones are space-separated, emails lowercased.
type Contact struct {
	ID      int64
	Account string
	Book    string
	Href    string
	ETag    string
	UID     string
	Name    string
	Org     string
	Emails  string
	Phones  string
	Raw     string
}

func (s *Store) UpsertBook(account, href, name string) error {
	if _, err := s.db.Exec(`INSERT INTO ab_books (account, href, name) VALUES (?, ?, ?)
		ON CONFLICT (account, href) DO UPDATE SET name = excluded.name`, account, href, name); err != nil {
		return err
	}
	return s.writeMeta(account, href)
}

func (s *Store) writeMeta(account, href string) error {
	if s.root == nil {
		return nil
	}
	var m filestore.Meta
	err := s.db.QueryRow(`SELECT href, name, sync_token FROM ab_books WHERE account = ? AND href = ?`, account, href).
		Scan(&m.Href, &m.Name, &m.SyncToken)
	if err != nil {
		return err
	}
	return filestore.WriteMeta(s.root(account), filestore.DirName(m.Name, m.Href), m)
}

func (s *Store) bookName(account, href string) string {
	var name string
	s.db.QueryRow(`SELECT name FROM ab_books WHERE account = ? AND href = ?`, account, href).Scan(&name)
	return name
}

func (s *Store) Books(account string) ([]Book, error) {
	q := `SELECT account, href, name, sync_token FROM ab_books`
	var args []any
	if account != "" {
		q += ` WHERE account = ?`
		args = append(args, account)
	}
	rows, err := s.db.Query(q+` ORDER BY account, name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Book
	for rows.Next() {
		var b Book
		if err := rows.Scan(&b.Account, &b.Href, &b.Name, &b.SyncToken); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) SetSyncToken(account, href, token string) error {
	if _, err := s.db.Exec(`UPDATE ab_books SET sync_token = ? WHERE account = ? AND href = ?`, token, account, href); err != nil {
		return err
	}
	return s.writeMeta(account, href)
}

func (s *Store) removeFiles(query string, args ...any) error {
	if s.root == nil {
		return nil
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return err
	}
	var files []string
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			rows.Close()
			return err
		}
		files = append(files, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	account, _ := args[0].(string)
	for _, f := range files {
		if err := filestore.RemoveItem(s.root(account), f); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ClearBook(account, href string) error {
	if err := s.removeFiles(`SELECT file FROM ab_contacts WHERE account = ? AND book = ?`, account, href); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM ab_contacts WHERE account = ? AND book = ?`, account, href); err != nil {
		return err
	}
	return s.SetSyncToken(account, href, "")
}

// Put writes the contact's .vcf file (when a root is set) and indexes it.
func (s *Store) Put(c Contact) error {
	file := ""
	if s.root != nil {
		var err error
		file, err = filestore.WriteItem(s.root(c.Account), filestore.DirName(s.bookName(c.Account, c.Book), c.Book),
			filestore.ResourceFile(c.Href), []byte(c.Raw))
		if err != nil {
			return err
		}
	}
	return s.putRow(c, file)
}

func (s *Store) putRow(c Contact, file string) error {
	_, err := s.db.Exec(`INSERT INTO ab_contacts (account, book, href, etag, uid, fn, org, emails, phones, raw, file)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (account, href) DO UPDATE SET book = excluded.book, etag = excluded.etag, uid = excluded.uid,
			fn = excluded.fn, org = excluded.org, emails = excluded.emails, phones = excluded.phones,
			raw = excluded.raw, file = excluded.file`,
		c.Account, c.Book, c.Href, c.ETag, c.UID, c.Name, c.Org, c.Emails, c.Phones, c.Raw, file)
	return err
}

func (s *Store) Delete(account, href string) error {
	if err := s.removeFiles(`SELECT file FROM ab_contacts WHERE account = ? AND href = ?`, account, href); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM ab_contacts WHERE account = ? AND href = ?`, account, href)
	return err
}

type Query struct {
	Account string
	Book    string
	Text    string // every word must match name, organisation, email or phone
	Limit   int
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (s *Store) Search(q Query) ([]Contact, error) {
	var where []string
	var args []any
	if q.Account != "" {
		where = append(where, `account = ?`)
		args = append(args, q.Account)
	}
	if q.Book != "" {
		where = append(where, `book = ?`)
		args = append(args, q.Book)
	}
	for _, w := range strings.Fields(strings.ToLower(q.Text)) {
		p := "%" + likeEscape(w) + "%"
		where = append(where, `(lower(fn) LIKE ? ESCAPE '\' OR lower(org) LIKE ? ESCAPE '\' OR emails LIKE ? ESCAPE '\' OR phones LIKE ? ESCAPE '\')`)
		args = append(args, p, p, p, p)
	}
	sqlText := `SELECT id, account, book, href, etag, uid, fn, org, emails, phones, raw FROM ab_contacts`
	if len(where) > 0 {
		sqlText += ` WHERE ` + strings.Join(where, ` AND `)
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 200
	}
	sqlText += ` ORDER BY lower(fn), id LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Contact
	for rows.Next() {
		var c Contact
		if err := rows.Scan(&c.ID, &c.Account, &c.Book, &c.Href, &c.ETag, &c.UID, &c.Name, &c.Org, &c.Emails, &c.Phones, &c.Raw); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) Get(id int64) (Contact, error) {
	var c Contact
	err := s.db.QueryRow(`SELECT id, account, book, href, etag, uid, fn, org, emails, phones, raw FROM ab_contacts WHERE id = ?`, id).
		Scan(&c.ID, &c.Account, &c.Book, &c.Href, &c.ETag, &c.UID, &c.Name, &c.Org, &c.Emails, &c.Phones, &c.Raw)
	return c, err
}

// ResetAccount drops the account's index rows. The files on disk stay.
func (s *Store) ResetAccount(account string) error {
	if _, err := s.db.Exec(`DELETE FROM ab_contacts WHERE account = ?`, account); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM ab_books WHERE account = ?`, account)
	return err
}
