// SPDX-License-Identifier: Apache-2.0

package thunderbird

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func makeDB(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "abook.sqlite")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE properties (card TEXT, name TEXT, value TEXT); CREATE TABLE lists (uid TEXT); CREATE TABLE list_cards (list TEXT, card TEXT)`); err != nil {
		t.Fatal(err)
	}
	add := func(card string, kv ...string) {
		for i := 0; i < len(kv); i += 2 {
			if _, err := db.Exec(`INSERT INTO properties VALUES (?, ?, ?)`, card, kv[i], kv[i+1]); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("c1", "DisplayName", "Oren Einstein", "FirstName", "Oren", "LastName", "Einstein", "PrimaryEmail", "oren@example.com", "WorkPhone", "+1 555 0100", "Company", "Kamatera", "Notes", "VPS\nprovider")
	add("c2", "PrimaryEmail", "collected@example.org") // collected address: no name at all
	add("c3", "Company", "No name, no email")          // unusable
	add("c4", "DisplayName", "Dan Volpe", "SecondEmail", "dan@example.net")
	return p
}

func TestReadConvertsToVCards(t *testing.T) {
	cards, err := Read(makeDB(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 3 {
		t.Fatalf("the unusable card must be skipped: got %d", len(cards))
	}
	c := cards[0]
	if c.PreferredValue("FN") != "Oren Einstein" || c.Name().FamilyName != "Einstein" || c.PreferredValue("EMAIL") != "oren@example.com" ||
		c.PreferredValue("ORG") != "Kamatera" || !strings.Contains(c.PreferredValue("NOTE"), "provider") || c.PreferredValue("TEL") != "+1 555 0100" {
		t.Fatalf("card 1: %v", c)
	}
	if cards[1].PreferredValue("FN") != "collected@example.org" {
		t.Fatalf("a card with only an address is named after it: %v", cards[1])
	}
	if cards[2].PreferredValue("EMAIL") != "dan@example.net" {
		t.Fatalf("second email is used when there is no primary: %v", cards[2])
	}
}

func TestReadRefusesAFileThatIsNotAnAddressBook(t *testing.T) {
	p := filepath.Join(t.TempDir(), "other.sqlite")
	db, _ := sql.Open("sqlite", p)
	db.Exec(`CREATE TABLE x (a)`)
	db.Close()
	if _, err := Read(p); err == nil {
		t.Fatal("must refuse")
	}
	if _, err := Read(filepath.Join(t.TempDir(), "missing.sqlite")); err == nil {
		t.Fatal("must refuse a missing file")
	}
}
