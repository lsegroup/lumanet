// SPDX-License-Identifier: Apache-2.0

package contacts

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"
)

var (
	ErrConflict = errors.New("this contact was changed somewhere else; synchronise and try again")
	ErrNotFound = errors.New("no such contact")
)

// ContactEdit is the new content of a contact. Fields not listed here (photo,
// birthday, addresses, custom fields) stay exactly as they are on the server.
type ContactEdit struct {
	Name   string
	Org    string
	Title  string
	Note   string
	Emails []string
	Phones []string
}

func clean(list []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range list {
		v = strings.TrimSpace(v)
		if v != "" && !seen[strings.ToLower(v)] {
			seen[strings.ToLower(v)] = true
			out = append(out, v)
		}
	}
	return out
}

// replaceValues sets the values of a multi-value field to list, keeping the
// TYPE and other parameters of values that stay.
func replaceValues(card vcard.Card, field string, list []string) {
	old := card[field]
	delete(card, field)
	for _, v := range clean(list) {
		f := &vcard.Field{Value: v}
		for _, o := range old {
			if strings.EqualFold(strings.TrimSpace(o.Value), v) {
				f.Params = o.Params
				break
			}
		}
		card.Add(field, f)
	}
}

func setOrDelete(card vcard.Card, field, v string) {
	if v = strings.TrimSpace(v); v == "" {
		delete(card, field)
		return
	}
	card.SetValue(field, v)
}

func isPreconditionFailed(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "412") || strings.Contains(strings.ToLower(err.Error()), "precondition"))
}

func (s *Store) Raw(account, href string) (Contact, error) {
	var c Contact
	err := s.db.QueryRow(`SELECT id, account, book, href, etag, uid, fn, org, emails, phones, raw FROM ab_contacts WHERE account = ? AND href = ?`, account, href).
		Scan(&c.ID, &c.Account, &c.Book, &c.Href, &c.ETag, &c.UID, &c.Name, &c.Org, &c.Emails, &c.Phones, &c.Raw)
	return c, err
}

// Edit changes a contact on the server (only if it is unchanged there) and re-syncs.
func Edit(ctx context.Context, hc webdav.HTTPClient, davURL, account, href string, st *Store, e ContactEdit, logf Logf) error {
	stored, err := st.Raw(account, href)
	if err != nil {
		return ErrNotFound
	}
	card, err := vcard.NewDecoder(strings.NewReader(stored.Raw)).Decode()
	if err != nil {
		return fmt.Errorf("the stored contact cannot be read: %w", err)
	}
	if strings.TrimSpace(e.Name) == "" && len(clean(e.Emails)) == 0 {
		return errors.New("the contact needs a name or an email address")
	}
	name := strings.TrimSpace(e.Name)
	if name == "" {
		name = clean(e.Emails)[0]
	}
	card.SetValue(vcard.FieldFormattedName, name)
	setOrDelete(card, vcard.FieldOrganization, e.Org)
	setOrDelete(card, vcard.FieldTitle, e.Title)
	setOrDelete(card, vcard.FieldNote, e.Note)
	replaceValues(card, vcard.FieldEmail, e.Emails)
	replaceValues(card, vcard.FieldTelephone, e.Phones)
	if card.Value(vcard.FieldVersion) == "" {
		card.SetValue(vcard.FieldVersion, "4.0")
	}

	cl, err := carddav.NewClient(hc, davURL)
	if err != nil {
		return err
	}
	opts := &carddav.PutAddressObjectOptions{}
	if stored.ETag != "" {
		opts.IfMatch = webdav.ConditionalMatch(`"` + strings.Trim(stored.ETag, `"`) + `"`)
	}
	if _, err := cl.PutAddressObject(ctx, href, card, opts); err != nil {
		if isPreconditionFailed(err) {
			return ErrConflict
		}
		return fmt.Errorf("save contact: %w", err)
	}
	if err := Sync(ctx, hc, davURL, account, st, logf); err != nil {
		return fmt.Errorf("contact saved, but re-sync failed: %w", err)
	}
	return nil
}

// Remove deletes a contact on the server (only if it is unchanged there).
func Remove(ctx context.Context, hc webdav.HTTPClient, davURL, account, href string, st *Store) error {
	stored, err := st.Raw(account, href)
	if err != nil {
		return ErrNotFound
	}
	cl, err := webdav.NewClient(hc, davURL)
	if err != nil {
		return err
	}
	opts := &webdav.RemoveAllOptions{}
	if stored.ETag != "" {
		opts.IfMatch = webdav.ConditionalMatch(`"` + strings.Trim(stored.ETag, `"`) + `"`)
	}
	if err := cl.RemoveAll(ctx, href, opts); err != nil {
		if isPreconditionFailed(err) {
			return ErrConflict
		}
		return fmt.Errorf("delete contact: %w", err)
	}
	return st.Delete(account, href)
}
