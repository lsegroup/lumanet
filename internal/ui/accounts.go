// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/discover"
)

var (
	nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)
	hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
)

type accountInput struct {
	Name        string `json:"name"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Username    string `json:"username"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	DAVURL      string `json:"davUrl"`
	SMTPHost    string `json:"smtpHost"`
	SMTPPort    int    `json:"smtpPort"`
	Password    string `json:"password"`
	Edit        bool   `json:"edit"`
}

// oneLine keeps a display name safe for a mail header.
func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "<", "", ">", "", "\"", "").Replace(s))
}

func validPort(p int) bool { return p >= 1 && p <= 65535 }

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// validate checks the input and returns the account it describes.
func (in accountInput) validate() (config.Account, error) {
	a := config.Account{
		Name: strings.TrimSpace(in.Name), Email: strings.TrimSpace(in.Email), DisplayName: oneLine(in.DisplayName), Username: strings.TrimSpace(in.Username),
		Host: strings.TrimSpace(in.Host), Port: in.Port, DAVURL: strings.TrimSpace(in.DAVURL),
		SMTPHost: strings.TrimSpace(in.SMTPHost), SMTPPort: in.SMTPPort,
	}
	if !nameRe.MatchString(a.Name) {
		return a, errors.New("The account name may contain letters, digits, dot, dash and underscore (max 40).")
	}
	if _, err := mail.ParseAddress(a.Email); err != nil || !strings.Contains(a.Email, "@") {
		return a, errors.New("Enter a valid email address.")
	}
	if a.Username == "" {
		a.Username = a.Email
	}
	if !hostRe.MatchString(a.Host) {
		return a, errors.New("Enter the mail server name, for example mail.example.org.")
	}
	if a.Port == 0 {
		a.Port = 993
	}
	if !validPort(a.Port) {
		return a, errors.New("The mail server port must be between 1 and 65535.")
	}
	if a.SMTPHost != "" && !hostRe.MatchString(a.SMTPHost) {
		return a, errors.New("Enter the outgoing mail server name, or leave it empty to use the mail server.")
	}
	if a.SMTPPort != 0 && !validPort(a.SMTPPort) {
		return a, errors.New("The outgoing mail port must be between 1 and 65535.")
	}
	if a.DAVURL != "" {
		u, err := url.Parse(a.DAVURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname()))) {
			return a, errors.New("The calendar and contacts address must start with https:// (your password is sent to it).")
		}
	}
	return a, nil
}

func fingerprint(a config.Account, password string) [32]byte {
	return sha256.Sum256([]byte(strings.Join([]string{a.Host, fmt.Sprint(a.Port), a.Username, a.DAVURL, password}, "\x00")))
}

func (s *Server) rejectedBefore(fp [32]byte) bool {
	s.rejectMu.Lock()
	defer s.rejectMu.Unlock()
	return s.rejected[fp]
}

func (s *Server) markRejected(fp [32]byte) {
	s.rejectMu.Lock()
	defer s.rejectMu.Unlock()
	if s.rejected == nil {
		s.rejected = map[[32]byte]bool{}
	}
	s.rejected[fp] = true
}

func (s *Server) decodeAccount(w http.ResponseWriter, r *http.Request) (accountInput, config.Account, *config.File, bool) {
	if s.demo {
		fail(w, 400, "Demo mode: accounts cannot be changed.")
		return accountInput{}, config.Account{}, nil, false
	}
	var in accountInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		fail(w, 400, "Bad request.")
		return in, config.Account{}, nil, false
	}
	a, err := in.validate()
	if err != nil {
		fail(w, 400, err.Error())
		return in, a, nil, false
	}
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return in, a, nil, false
	}
	return in, a, cfg, true
}

func (s *Server) handleAccountTest(w http.ResponseWriter, r *http.Request) {
	in, a, cfg, ok := s.decodeAccount(w, r)
	if !ok {
		return
	}
	existing := cfg.Find(a.Name)
	pw := in.Password
	if pw == "" {
		if existing == nil || existing.AuthBlocked {
			fail(w, 400, "Enter the password.")
			return
		}
		stored, err := config.Password(a.Name)
		if err != nil {
			fail(w, 400, "No password is stored for this account. Enter it.")
			return
		}
		pw = stored
	}
	fp := fingerprint(a, pw)
	if s.rejectedBefore(fp) {
		fail(w, 409, "These exact login details were already rejected. Change the password or user name before testing again, so the account does not get locked.")
		return
	}
	res := s.ws.TestConnection(r.Context(), a, pw)
	if res.Rejected {
		s.markRejected(fp)
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleAccountSave(w http.ResponseWriter, r *http.Request) {
	in, a, cfg, ok := s.decodeAccount(w, r)
	if !ok {
		return
	}
	existing := cfg.Find(a.Name)
	switch {
	case in.Edit && existing == nil:
		fail(w, 404, "No such account.")
		return
	case !in.Edit && existing != nil:
		fail(w, 409, "An account with this name already exists.")
		return
	case !in.Edit && in.Password == "":
		fail(w, 400, "Enter the password.")
		return
	}
	if in.Password != "" {
		if err := config.SetPassword(a.Name, in.Password); err != nil {
			fail(w, 500, "The password could not be saved in the system keyring: "+err.Error())
			return
		}
	}
	if existing != nil && in.Password == "" {
		a.AuthBlocked = existing.AuthBlocked // a new password is what unblocks
	}
	if err := s.ws.Layout.Ensure(a.Name); err != nil {
		fail(w, 500, err.Error())
		return
	}
	cfg.Upsert(a)
	if err := cfg.Save(); err != nil {
		fail(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"saved": a.Name, "blocked": a.AuthBlocked})
}

func (s *Server) handleAccountRemove(w http.ResponseWriter, r *http.Request) {
	if s.demo {
		fail(w, 400, "Demo mode: accounts cannot be changed.")
		return
	}
	name := r.PathValue("name")
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if !cfg.Remove(name) {
		fail(w, 404, "No such account.")
		return
	}
	if err := cfg.Save(); err != nil {
		fail(w, 500, err.Error())
		return
	}
	config.DeletePassword(name)
	s.ws.Mail.ResetAccount(name)
	s.ws.Calendar.ResetAccount(name)
	s.ws.Contacts.ResetAccount(name)
	writeJSON(w, 200, map[string]string{"removed": name, "files": s.ws.Layout.Account(name)})
}

// policyFiles lists the administrator's domain policy files: a system-wide one
// and one in the user's lumanet folder.
func (s *Server) policyFiles() []string {
	return []string{"/etc/lumanet/domains.json", filepath.Join(s.ws.Layout.Root, "domains.json")}
}

// handleDiscover finds the servers for an email address. It never logs in.
func (s *Server) handleDiscover(w http.ResponseWriter, r *http.Request) {
	if s.demo {
		fail(w, 400, "Demo mode: accounts cannot be changed.")
		return
	}
	var in struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		fail(w, 400, "Bad request.")
		return
	}
	find := s.discover
	if find == nil {
		find = func(ctx context.Context, email string) (discover.Result, error) {
			return discover.Default(s.policyFiles()...).Discover(ctx, email)
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := find(ctx, in.Email)
	if err != nil {
		writeJSON(w, 200, map[string]any{"found": false, "error": err.Error(), "result": res})
		return
	}
	writeJSON(w, 200, map[string]any{"found": true, "result": res})
}

const (
	maxSignatures    = 20
	maxSignatureText = 8 << 10
)

// handleSignatures replaces the signatures of an account. Plain text only, as the composer is plain text.
func (s *Server) handleSignatures(w http.ResponseWriter, r *http.Request) {
	if s.demo {
		fail(w, 400, "Demo mode: nothing is saved.")
		return
	}
	var in struct {
		Account    string             `json:"account"`
		Signatures []config.Signature `json:"signatures"`
		Default    string             `json:"default"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&in); err != nil {
		fail(w, 400, "Bad request.")
		return
	}
	if len(in.Signatures) > maxSignatures {
		fail(w, 400, "At most 20 signatures per account.")
		return
	}
	seen := map[string]bool{}
	clean := make([]config.Signature, 0, len(in.Signatures))
	for _, sg := range in.Signatures {
		name := strings.TrimSpace(oneLine(sg.Name))
		text := strings.TrimRight(strings.ReplaceAll(strings.ReplaceAll(sg.Text, "\r\n", "\n"), "\r", "\n"), " \n\t")
		switch {
		case name == "" || len([]rune(name)) > 60:
			fail(w, 400, "Every signature needs a name of up to 60 characters.")
			return
		case seen[strings.ToLower(name)]:
			fail(w, 400, "Two signatures have the same name: "+name+".")
			return
		case len(text) > maxSignatureText:
			fail(w, 400, "The signature “"+name+"” is longer than 8000 characters.")
			return
		}
		seen[strings.ToLower(name)] = true
		clean = append(clean, config.Signature{Name: name, Text: text})
	}
	def := strings.TrimSpace(in.Default)
	if def != "" && !seen[strings.ToLower(def)] {
		fail(w, 400, "The default signature does not exist.")
		return
	}
	for _, sg := range clean {
		if strings.EqualFold(sg.Name, def) {
			def = sg.Name
		}
	}
	cfg, err := config.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	a := cfg.Find(in.Account)
	if a == nil {
		fail(w, 404, "No such account.")
		return
	}
	a.Signatures, a.DefaultSignature = clean, def
	if err := cfg.Save(); err != nil {
		fail(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"saved": len(clean)})
}
