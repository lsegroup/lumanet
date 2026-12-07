// SPDX-License-Identifier: Apache-2.0

package contacts

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"
	"github.com/google/uuid"

	"lse.group/lumanet/internal/dav"
)

const maxImport = 20000

// ParseVCards reads every card of a .vcf file (vCard 2.1/3.0/4.0). Cards that
// cannot be read are counted, not fatal.
func ParseVCards(r io.Reader) (cards []vcard.Card, bad int) {
	dec := vcard.NewDecoder(r)
	for len(cards) < maxImport {
		c, err := dec.Decode()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			bad++
			if bad > 1000 {
				break
			}
			continue
		}
		cards = append(cards, c)
	}
	return cards, bad
}

type ImportResult struct {
	Added   int      `json:"added"`
	Skipped int      `json:"skipped"` // already in the address book
	Bad     int      `json:"bad"`     // could not be used
	Failed  []string `json:"failed"`  // refused by the server
	Book    string   `json:"book"`
}

func cardEmails(c vcard.Card) []string {
	var out []string
	for _, e := range c.Values(vcard.FieldEmail) {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			out = append(out, e)
		}
	}
	return out
}

func cardName(c vcard.Card) string {
	if n := strings.TrimSpace(c.PreferredValue(vcard.FieldFormattedName)); n != "" {
		return n
	}
	if n := c.Name(); n != nil {
		return strings.TrimSpace(n.GivenName + " " + n.FamilyName)
	}
	return ""
}

// ensureBook returns the address book with this name, creating it on the server
// (MKCOL) if the user has none yet.
func ensureBook(ctx context.Context, hc webdav.HTTPClient, davURL, account, name string, st *Store, logf Logf) (Book, error) {
	find := func() (*Book, error) {
		books, err := st.Books(account)
		if err != nil {
			return nil, err
		}
		for i := range books {
			if books[i].Name == name || books[i].Href == name {
				return &books[i], nil
			}
		}
		return nil, nil
	}
	if b, err := find(); err != nil || b != nil {
		if b != nil {
			return *b, err
		}
		return Book{}, err
	}
	if err := Sync(ctx, hc, davURL, account, st, logf); err != nil {
		return Book{}, err
	}
	if b, err := find(); err != nil || b != nil {
		if b != nil {
			return *b, err
		}
		return Book{}, err
	}

	cl, err := carddav.NewClient(hc, davURL)
	if err != nil {
		return Book{}, err
	}
	principal, err := dav.Principal(ctx, hc, davURL, cl.FindCurrentUserPrincipal)
	if err != nil {
		return Book{}, fmt.Errorf("find your folder: %w", err)
	}
	home, err := cl.FindAddressBookHomeSet(ctx, principal)
	if err != nil || home == "" {
		home = principal
	}
	base, _ := url.Parse(davURL)
	target := *base
	target.Path = strings.TrimSuffix(home, "/") + "/" + url.PathEscape(name) + "/"
	body := `<?xml version="1.0" encoding="UTF-8"?><D:mkcol xmlns:D="DAV:" xmlns:CR="urn:ietf:params:xml:ns:carddav"><D:set><D:prop>` +
		`<D:resourcetype><D:collection/><CR:addressbook/></D:resourcetype><D:displayname>` + xmlEscape(name) + `</D:displayname></D:prop></D:set></D:mkcol>`
	req, _ := http.NewRequestWithContext(ctx, "MKCOL", target.String(), bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := hc.Do(req)
	if err != nil {
		return Book{}, fmt.Errorf("create the address book: %w", err)
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusMethodNotAllowed { // 405: it already exists
		return Book{}, fmt.Errorf("the server refused to create the address book (%s)", resp.Status)
	}
	if err := Sync(ctx, hc, davURL, account, st, logf); err != nil {
		return Book{}, err
	}
	b, err := find()
	if err != nil {
		return Book{}, err
	}
	if b == nil {
		return Book{}, errors.New("the address book was created but could not be found afterwards")
	}
	return *b, nil
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// Import adds cards to the named address book (created if missing). A card is
// skipped when its UID, or every one of its email addresses, is already known.
func Import(ctx context.Context, hc webdav.HTTPClient, davURL, account, bookName string, st *Store, cards []vcard.Card, logf Logf) (ImportResult, error) {
	res := ImportResult{Failed: []string{}}
	if len(cards) > maxImport {
		return res, fmt.Errorf("at most %d contacts can be imported at once", maxImport)
	}
	book, err := ensureBook(ctx, hc, davURL, account, bookName, st, logf)
	if err != nil {
		return res, err
	}
	res.Book = book.Name

	known, err := st.Search(Query{Account: account, Limit: 1 << 30})
	if err != nil {
		return res, err
	}
	uids, emails := map[string]bool{}, map[string]bool{}
	for _, c := range known {
		if c.UID != "" {
			uids[c.UID] = true
		}
		for _, e := range strings.Fields(c.Emails) {
			emails[e] = true
		}
	}
	cl, err := carddav.NewClient(hc, davURL)
	if err != nil {
		return res, err
	}
	for _, card := range cards {
		if cardName(card) == "" && len(cardEmails(card)) == 0 {
			res.Bad++
			continue
		}
		uid := strings.TrimSpace(card.Value(vcard.FieldUID))
		em := cardEmails(card)
		dup := uid != "" && uids[uid]
		if !dup && len(em) > 0 {
			dup = true
			for _, e := range em {
				if !emails[e] {
					dup = false
				}
			}
		}
		if dup {
			res.Skipped++
			continue
		}
		if uid == "" {
			uid = uuid.NewString()
		}
		card.SetValue(vcard.FieldUID, uid)
		card.SetValue(vcard.FieldVersion, "4.0")
		if card.PreferredValue(vcard.FieldFormattedName) == "" {
			name := cardName(card)
			if name == "" {
				name = em[0]
			}
			card.SetValue(vcard.FieldFormattedName, name)
		}
		if _, err := cl.PutAddressObject(ctx, book.Href+uid+".vcf", card, nil); err != nil {
			if strings.Contains(err.Error(), "401") {
				return res, err
			}
			res.Failed = append(res.Failed, cardName(card)+": "+err.Error())
			if len(res.Failed) >= 20 {
				return res, errors.New("the server keeps refusing contacts, stopped: " + err.Error())
			}
			continue
		}
		uids[uid] = true
		for _, e := range em {
			emails[e] = true
		}
		res.Added++
	}
	if err := Sync(ctx, hc, davURL, account, st, logf); err != nil {
		return res, fmt.Errorf("contacts were added, but reading them back failed: %w", err)
	}
	return res, nil
}

// CreateIn adds one new contact to the named address book, creating the book on
// the server first if the account has none.
func CreateIn(ctx context.Context, hc webdav.HTTPClient, davURL, account string, st *Store, nc NewContact, logf Logf) (string, error) {
	book, err := ensureBook(ctx, hc, davURL, account, nc.Book, st, logf)
	if err != nil {
		return "", err
	}
	nc.Book = book.Href
	return Create(ctx, hc, davURL, account, st, nc, logf)
}
