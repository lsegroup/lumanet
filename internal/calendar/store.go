// SPDX-License-Identifier: Apache-2.0

package calendar

import (
	"database/sql"
	"time"

	"lse.group/lumanet/internal/filestore"
)

const schema = `
CREATE TABLE IF NOT EXISTS cal_collections (
	account    TEXT NOT NULL,
	href       TEXT NOT NULL,
	name       TEXT NOT NULL DEFAULT '',
	color      TEXT NOT NULL DEFAULT '',
	sync_token TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (account, href)
);
CREATE TABLE IF NOT EXISTS cal_events (
	id        INTEGER PRIMARY KEY,
	account   TEXT NOT NULL,
	calendar  TEXT NOT NULL,
	href      TEXT NOT NULL,
	etag      TEXT NOT NULL DEFAULT '',
	uid       TEXT NOT NULL DEFAULT '',
	summary   TEXT NOT NULL DEFAULT '',
	location  TEXT NOT NULL DEFAULT '',
	dtstart   INTEGER NOT NULL,
	dtend     INTEGER NOT NULL,
	all_day   INTEGER NOT NULL DEFAULT 0,
	recurring INTEGER NOT NULL DEFAULT 0,
	raw       TEXT NOT NULL,
	file      TEXT NOT NULL DEFAULT '',
	UNIQUE (account, href)
);
CREATE INDEX IF NOT EXISTS idx_cal_events_range ON cal_events (dtstart, dtend);
CREATE INDEX IF NOT EXISTS idx_cal_events_cal ON cal_events (account, calendar);
`

// Store indexes events in SQLite. When a root is set (SetRoot), every event
// is also kept as an .ics file there, and those files are the source of truth.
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

// SetRoot sets the calendar folder of an account, e.g. ~/.lumanet/<account>/calendar.
func (s *Store) SetRoot(f func(account string) string) { s.root = f }

type Collection struct {
	Account   string
	Href      string
	Name      string
	Color     string
	SyncToken string
}

// Event is the indexed form of one calendar resource (.ics). For recurring
// events Start/End describe the first instance and Raw holds the full
// iCalendar text including overrides.
type Event struct {
	ID        int64
	Account   string
	Calendar  string // collection href
	Href      string
	ETag      string
	UID       string
	Summary   string
	Location  string
	Start     time.Time
	End       time.Time
	AllDay    bool
	Recurring bool
	Raw       string
}

func (s *Store) UpsertCollection(account, href, name, color string) error {
	if _, err := s.db.Exec(`INSERT INTO cal_collections (account, href, name, color) VALUES (?, ?, ?, ?)
		ON CONFLICT (account, href) DO UPDATE SET name = excluded.name, color = excluded.color`,
		account, href, name, color); err != nil {
		return err
	}
	return s.writeMeta(account, href)
}

func (s *Store) writeMeta(account, href string) error {
	if s.root == nil {
		return nil
	}
	var m filestore.Meta
	err := s.db.QueryRow(`SELECT href, name, color, sync_token FROM cal_collections WHERE account = ? AND href = ?`, account, href).
		Scan(&m.Href, &m.Name, &m.Color, &m.SyncToken)
	if err != nil {
		return err
	}
	return filestore.WriteMeta(s.root(account), filestore.DirName(m.Name, m.Href), m)
}

func (s *Store) collectionName(account, href string) string {
	var name string
	s.db.QueryRow(`SELECT name FROM cal_collections WHERE account = ? AND href = ?`, account, href).Scan(&name)
	return name
}

func (s *Store) Collections(account string) ([]Collection, error) {
	q := `SELECT account, href, name, color, sync_token FROM cal_collections`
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
	var out []Collection
	for rows.Next() {
		var c Collection
		if err := rows.Scan(&c.Account, &c.Href, &c.Name, &c.Color, &c.SyncToken); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) SetSyncToken(account, href, token string) error {
	if _, err := s.db.Exec(`UPDATE cal_collections SET sync_token = ? WHERE account = ? AND href = ?`, token, account, href); err != nil {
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

func (s *Store) ClearCollection(account, href string) error {
	if err := s.removeFiles(`SELECT file FROM cal_events WHERE account = ? AND calendar = ?`, account, href); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM cal_events WHERE account = ? AND calendar = ?`, account, href); err != nil {
		return err
	}
	return s.SetSyncToken(account, href, "")
}

// Put writes the event's .ics file (when a root is set) and indexes it.
func (s *Store) Put(e Event) error {
	file := ""
	if s.root != nil {
		var err error
		file, err = filestore.WriteItem(s.root(e.Account), filestore.DirName(s.collectionName(e.Account, e.Calendar), e.Calendar),
			filestore.ResourceFile(e.Href), []byte(e.Raw))
		if err != nil {
			return err
		}
	}
	return s.putRow(e, file)
}

func (s *Store) putRow(e Event, file string) error {
	_, err := s.db.Exec(`INSERT INTO cal_events
		(account, calendar, href, etag, uid, summary, location, dtstart, dtend, all_day, recurring, raw, file)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (account, href) DO UPDATE SET
			calendar = excluded.calendar, etag = excluded.etag, uid = excluded.uid, summary = excluded.summary,
			location = excluded.location, dtstart = excluded.dtstart, dtend = excluded.dtend,
			all_day = excluded.all_day, recurring = excluded.recurring, raw = excluded.raw, file = excluded.file`,
		e.Account, e.Calendar, e.Href, e.ETag, e.UID, e.Summary, e.Location, e.Start.Unix(), e.End.Unix(),
		e.AllDay, e.Recurring, e.Raw, file)
	return err
}

func (s *Store) Delete(account, href string) error {
	if err := s.removeFiles(`SELECT file FROM cal_events WHERE account = ? AND href = ?`, account, href); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM cal_events WHERE account = ? AND href = ?`, account, href)
	return err
}

// Candidates returns the events that can have an instance in [from, to):
// non-recurring ones by their time range, every recurring one that starts
// before `to`.
func (s *Store) Candidates(account string, from, to time.Time) ([]Event, error) {
	q := `SELECT id, account, calendar, href, etag, uid, summary, location, dtstart, dtend, all_day, recurring, raw
		FROM cal_events WHERE ((recurring = 0 AND dtstart < ? AND dtend >= ?) OR (recurring = 1 AND dtstart < ?))`
	args := []any{to.Unix(), from.Unix(), to.Unix()}
	if account != "" {
		q += ` AND account = ?`
		args = append(args, account)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var start, end int64
		if err := rows.Scan(&e.ID, &e.Account, &e.Calendar, &e.Href, &e.ETag, &e.UID, &e.Summary, &e.Location,
			&start, &end, &e.AllDay, &e.Recurring, &e.Raw); err != nil {
			return nil, err
		}
		e.Start, e.End = time.Unix(start, 0), time.Unix(end, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ResetAccount drops the account's index rows. The files on disk stay.
func (s *Store) ResetAccount(account string) error {
	if _, err := s.db.Exec(`DELETE FROM cal_events WHERE account = ?`, account); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM cal_collections WHERE account = ?`, account)
	return err
}

// Get returns the stored event of a resource.
func (s *Store) Get(account, href string) (Event, error) {
	var e Event
	var start, end int64
	err := s.db.QueryRow(`SELECT id, account, calendar, href, etag, uid, summary, location, dtstart, dtend, all_day, recurring, raw
		FROM cal_events WHERE account = ? AND href = ?`, account, href).
		Scan(&e.ID, &e.Account, &e.Calendar, &e.Href, &e.ETag, &e.UID, &e.Summary, &e.Location, &start, &end, &e.AllDay, &e.Recurring, &e.Raw)
	e.Start, e.End = time.Unix(start, 0), time.Unix(end, 0)
	return e, err
}
