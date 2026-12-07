// SPDX-License-Identifier: Apache-2.0

// Package thunderbird reads the address books of a Thunderbird profile on this
// computer, read-only, so their contacts can be imported into lumanet.
package thunderbird

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/emersion/go-vcard"

	_ "modernc.org/sqlite"
)

type Source struct {
	Label string `json:"label"`
	Path  string `json:"path"`
	Count int    `json:"count"`
}

func profileRoots() []string {
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		return []string{filepath.Join(os.Getenv("APPDATA"), "Thunderbird", "Profiles")}
	case "darwin":
		return []string{filepath.Join(home, "Library", "Thunderbird", "Profiles")}
	}
	return []string{
		filepath.Join(home, ".thunderbird"),
		filepath.Join(home, "snap", "thunderbird", "common", ".thunderbird"),
		filepath.Join(home, ".var", "app", "org.mozilla.Thunderbird", ".thunderbird"),
	}
}

var books = map[string]string{"abook.sqlite": "Personal Address Book", "history.sqlite": "Collected Addresses"}

// Find lists the address books of every Thunderbird profile found.
func Find() []Source {
	var out []Source
	for _, root := range profileRoots() {
		dirs, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, d := range dirs {
			if !d.IsDir() {
				continue
			}
			for file, label := range books {
				p := filepath.Join(root, d.Name(), file)
				if _, err := os.Stat(p); err != nil {
					continue
				}
				cards, err := Read(p)
				if err != nil || len(cards) == 0 {
					continue
				}
				out = append(out, Source{Label: label, Path: p, Count: len(cards)})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// copyDB copies the database and its write-ahead log to a temporary folder, so
// reading never disturbs a running Thunderbird and sees its latest changes.
func copyDB(path string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "lumanet-tb-")
	if err != nil {
		return "", nil, err
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		in, err := os.Open(path + suffix)
		if err != nil {
			if suffix == "" {
				os.RemoveAll(dir)
				return "", nil, err
			}
			continue
		}
		out, err := os.OpenFile(filepath.Join(dir, "db.sqlite"+suffix), os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			in.Close()
			os.RemoveAll(dir)
			return "", nil, err
		}
		_, err = io.Copy(out, in)
		in.Close()
		out.Close()
		if err != nil {
			os.RemoveAll(dir)
			return "", nil, err
		}
	}
	return filepath.Join(dir, "db.sqlite"), func() { os.RemoveAll(dir) }, nil
}

// Read converts the cards of one Thunderbird address book file to vCards.
func Read(path string) ([]vcard.Card, error) {
	cp, cleanup, err := copyDB(path)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	db, err := sql.Open("sqlite", "file:"+cp+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT card, name, value FROM properties ORDER BY card`)
	if err != nil {
		return nil, fmt.Errorf("not a Thunderbird address book: %w", err)
	}
	defer rows.Close()
	props := map[string]map[string]string{}
	var order []string
	for rows.Next() {
		var card, name string
		var value any
		if err := rows.Scan(&card, &name, &value); err != nil {
			return nil, err
		}
		if props[card] == nil {
			props[card] = map[string]string{}
			order = append(order, card)
		}
		props[card][name] = strings.TrimSpace(fmt.Sprint(value))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var cards []vcard.Card
	for _, id := range order {
		if c, ok := toCard(props[id]); ok {
			cards = append(cards, c)
		}
	}
	return cards, nil
}

func toCard(p map[string]string) (vcard.Card, bool) {
	email := firstNonEmpty(p["PrimaryEmail"], p["SecondEmail"])
	name := firstNonEmpty(p["DisplayName"], strings.TrimSpace(p["FirstName"]+" "+p["LastName"]), email)
	if email == "" && name == "" {
		return nil, false
	}
	c := make(vcard.Card)
	c.SetValue(vcard.FieldVersion, "4.0")
	c.SetValue(vcard.FieldFormattedName, name)
	if p["FirstName"] != "" || p["LastName"] != "" {
		c.SetName(&vcard.Name{GivenName: p["FirstName"], FamilyName: p["LastName"]})
	}
	for _, k := range []string{"PrimaryEmail", "SecondEmail"} {
		if p[k] != "" {
			c.AddValue(vcard.FieldEmail, p[k])
		}
	}
	for _, t := range []struct{ key, typ string }{{"WorkPhone", "work"}, {"HomePhone", "home"}, {"CellularNumber", "cell"}, {"FaxNumber", "fax"}} {
		if p[t.key] != "" {
			c.Add(vcard.FieldTelephone, &vcard.Field{Value: p[t.key], Params: vcard.Params{vcard.ParamType: []string{t.typ}}})
		}
	}
	if p["Company"] != "" {
		c.SetValue(vcard.FieldOrganization, p["Company"])
	}
	if p["JobTitle"] != "" {
		c.SetValue(vcard.FieldTitle, p["JobTitle"])
	}
	if p["Notes"] != "" {
		c.SetValue(vcard.FieldNote, p["Notes"])
	}
	return c, true
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}
