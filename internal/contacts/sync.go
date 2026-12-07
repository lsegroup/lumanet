// SPDX-License-Identifier: Apache-2.0

package contacts

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"
	"github.com/google/uuid"

	"lse.group/lumanet/internal/auth"
	"lse.group/lumanet/internal/dav"
)

type Logf func(format string, args ...any)

var fullData = carddav.AddressDataRequest{AllProp: true}

func toContact(account, book string, obj carddav.AddressObject) (Contact, error) {
	var raw bytes.Buffer
	if err := vcard.NewEncoder(&raw).Encode(obj.Card); err != nil {
		return Contact{}, err
	}
	card := obj.Card
	name := card.PreferredValue(vcard.FieldFormattedName)
	if name == "" {
		if n := card.Name(); n != nil {
			name = strings.TrimSpace(n.GivenName + " " + n.FamilyName)
		}
	}
	var emails, phones []string
	for _, e := range card.Values(vcard.FieldEmail) {
		emails = append(emails, strings.ToLower(strings.TrimSpace(e)))
	}
	for _, p := range card.Values(vcard.FieldTelephone) {
		phones = append(phones, strings.TrimSpace(p))
	}
	return Contact{
		Account: account, Book: book, Href: obj.Path, ETag: obj.ETag,
		UID: card.Value(vcard.FieldUID), Name: name,
		Org:    strings.ReplaceAll(card.PreferredValue(vcard.FieldOrganization), ";", " "),
		Emails: strings.Join(emails, " "), Phones: strings.Join(phones, ", "),
		Raw: raw.String(),
	}, nil
}

// Sync mirrors every address book of the account using sync-collection
// (RFC 6578), with a full resync when the server rejects the stored token.
func Sync(ctx context.Context, hc webdav.HTTPClient, davURL, account string, st *Store, logf Logf) error {
	cl, err := carddav.NewClient(hc, davURL)
	if err != nil {
		return err
	}
	principal, err := dav.Principal(ctx, hc, davURL, cl.FindCurrentUserPrincipal)
	if err != nil {
		return fmt.Errorf("find principal: %w", err)
	}
	home, err := cl.FindAddressBookHomeSet(ctx, principal)
	if err != nil {
		return fmt.Errorf("find address book home: %w", err)
	}
	books, err := cl.FindAddressBooks(ctx, home)
	if err != nil {
		return fmt.Errorf("list address books: %w", err)
	}
	for _, b := range books {
		if err := st.UpsertBook(account, b.Path, b.Name); err != nil {
			return err
		}
		if err := syncBook(ctx, cl, account, b, st, logf); err != nil {
			return fmt.Errorf("address book %q: %w", b.Name, err)
		}
	}
	return nil
}

func syncBook(ctx context.Context, cl *carddav.Client, account string, b carddav.AddressBook, st *Store, logf Logf) error {
	known, err := st.Books(account)
	if err != nil {
		return err
	}
	var token string
	for _, k := range known {
		if k.Href == b.Path {
			token = k.SyncToken
		}
	}

	res, err := cl.SyncCollection(ctx, b.Path, &carddav.SyncQuery{DataRequest: fullData, SyncToken: token})
	if err != nil && auth.IsRejected(err) {
		return err
	}
	if err != nil && token != "" {
		logf("%s/%s: incremental sync not possible, reading the whole list again", account, b.Name)
		if err := st.ClearBook(account, b.Path); err != nil {
			return err
		}
		res, err = cl.SyncCollection(ctx, b.Path, &carddav.SyncQuery{DataRequest: fullData})
	}
	if err != nil {
		return auth.Readable(err)
	}

	for _, href := range res.Deleted {
		if err := st.Delete(account, href); err != nil {
			return err
		}
	}
	updated, err := withData(ctx, cl, b.Path, res.Updated)
	if err != nil {
		return err
	}
	stored := 0
	for _, obj := range updated {
		if obj.Card == nil {
			logf("%s/%s: %s returned no vCard data, skipped", account, b.Name, obj.Path)
			continue
		}
		c, err := toContact(account, b.Path, obj)
		if err != nil {
			logf("%s/%s: %s skipped: %v", account, b.Name, obj.Path, err)
			continue
		}
		if err := st.Put(c); err != nil {
			return err
		}
		stored++
	}
	if err := st.SetSyncToken(account, b.Path, res.SyncToken); err != nil {
		return err
	}
	logf("%s/%s: %d updated, %d removed", account, b.Name, stored, len(res.Deleted))
	return nil
}

// withData fetches the vCards of sync-report entries that came back without
// data (RFC 6578 servers such as Radicale only list changed members).
func withData(ctx context.Context, cl *carddav.Client, book string, objs []carddav.AddressObject) ([]carddav.AddressObject, error) {
	var out []carddav.AddressObject
	var need []string
	for _, o := range objs {
		if o.Card != nil {
			out = append(out, o)
		} else {
			need = append(need, o.Path)
		}
	}
	for i := 0; i < len(need); i += 100 {
		got, err := cl.MultiGetAddressBook(ctx, book, &carddav.AddressBookMultiGet{
			Paths: need[i:min(i+100, len(need))], DataRequest: fullData,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

type NewContact struct {
	Book   string // address book name or href
	Name   string
	Org    string
	Emails []string
	Phones []string
}

// Create writes a new contact to the server and re-syncs that account.
func Create(ctx context.Context, hc webdav.HTTPClient, davURL, account string, st *Store, nc NewContact, logf Logf) (string, error) {
	books, err := st.Books(account)
	if err != nil {
		return "", err
	}
	var target *Book
	for i := range books {
		if books[i].Href == nc.Book || books[i].Name == nc.Book {
			target = &books[i]
		}
	}
	if target == nil {
		return "", fmt.Errorf("unknown address book %q (run sync first)", nc.Book)
	}

	uid := uuid.NewString()
	card := make(vcard.Card)
	card.SetValue(vcard.FieldVersion, "4.0")
	card.SetValue(vcard.FieldUID, uid)
	card.SetValue(vcard.FieldFormattedName, nc.Name)
	if nc.Org != "" {
		card.SetValue(vcard.FieldOrganization, nc.Org)
	}
	for _, e := range nc.Emails {
		card.AddValue(vcard.FieldEmail, e)
	}
	for _, p := range nc.Phones {
		card.AddValue(vcard.FieldTelephone, p)
	}

	cl, err := carddav.NewClient(hc, davURL)
	if err != nil {
		return "", err
	}
	if _, err := cl.PutAddressObject(ctx, target.Href+uid+".vcf", card, nil); err != nil {
		return "", fmt.Errorf("create contact: %w", err)
	}
	if err := Sync(ctx, hc, davURL, account, st, logf); err != nil {
		return uid, fmt.Errorf("contact created but re-sync failed: %w", err)
	}
	return uid, nil
}
