// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/emersion/go-vcard"

	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/contacts"
	"lse.group/lumanet/internal/contacts/thunderbird"
)

// handleContactSources lists address books found in Thunderbird on this computer.
func (s *Server) handleContactSources(w http.ResponseWriter, r *http.Request) {
	src := s.thunderbirdSources
	if src == nil {
		src = thunderbird.Find
	}
	list := src()
	if list == nil {
		list = []thunderbird.Source{}
	}
	writeJSON(w, 200, map[string]any{"sources": list})
}

type importInput struct {
	Account string   `json:"account"`
	Source  string   `json:"source"` // "file" or "thunderbird"
	VCF     string   `json:"vcf"`
	Paths   []string `json:"paths"`
}

// handleContactImport adds contacts from a .vcf file or from Thunderbird to the
// account's address book on the server (created if missing) and indexes them.
func (s *Server) handleContactImport(w http.ResponseWriter, r *http.Request) {
	if s.demo {
		fail(w, 400, "Demo mode: nothing is imported.")
		return
	}
	var in importInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&in); err != nil {
		fail(w, 400, "Bad request.")
		return
	}
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	var acct *config.Account
	for i := range cfg.Accounts {
		a := &cfg.Accounts[i]
		if (in.Account == "" || a.Name == in.Account) && a.DAVURL != "" && !a.AuthBlocked {
			acct = a
			break
		}
	}
	if acct == nil {
		fail(w, 409, "No account with a calendar and contacts server is ready. Check Settings → Accounts.")
		return
	}

	var cards []vcard.Card
	bad := 0
	switch in.Source {
	case "file":
		cards, bad = contacts.ParseVCards(strings.NewReader(in.VCF))
	case "thunderbird":
		src := s.thunderbirdSources
		if src == nil {
			src = thunderbird.Find
		}
		allowed := map[string]bool{}
		for _, x := range src() {
			allowed[x.Path] = true
		}
		for _, p := range in.Paths {
			if !allowed[p] { // only files that the scan itself found
				fail(w, 400, "That address book was not found.")
				return
			}
			c, err := thunderbird.Read(p)
			if err != nil {
				fail(w, 500, err.Error())
				return
			}
			cards = append(cards, c...)
		}
	default:
		fail(w, 400, "Unknown source.")
		return
	}
	if len(cards) == 0 {
		fail(w, 400, "There are no contacts to import.")
		return
	}
	if !s.importMu.TryLock() {
		fail(w, 409, "An import is already running.")
		return
	}
	defer s.importMu.Unlock()

	hc, err := app.DAVHTTP(*acct)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	res, err := contacts.Import(ctx, hc, acct.DAVURL, acct.Name, "Contacts", s.ws.Contacts, cards, func(string, ...any) {})
	res.Bad += bad
	switch {
	case app.IsAuthError(err):
		app.BlockAccount(cfg, acct.Name)
		fail(w, 401, "The server rejected the password. The account is blocked so it does not get locked; fix it under Settings → Accounts.")
		return
	case err != nil:
		writeJSON(w, 502, map[string]any{"error": err.Error(), "result": res})
		return
	}
	writeJSON(w, 200, map[string]any{"result": res})
}
