// SPDX-License-Identifier: Apache-2.0

package config

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"

	"github.com/zalando/go-keyring"

	"lse.group/lumanet/internal/layout"
)

const keyringService = "lumanet"

// Signature is a named block of text added to the end of a new message.
type Signature struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type Account struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	// DisplayName is the sender name on outgoing mail ("Ana Müller <ana@...>").
	DisplayName string `json:"display_name,omitempty"`
	Username    string `json:"username"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	// DAVURL is the CalDAV/CardDAV root, e.g. https://mail.example.org/radicale/
	DAVURL string `json:"dav_url,omitempty"`
	// SMTPHost defaults to Host; SMTPPort defaults to 465 (implicit TLS).
	SMTPHost string `json:"smtp_host,omitempty"`
	SMTPPort int    `json:"smtp_port,omitempty"`
	// Signatures are the account's choices in the composer; DefaultSignature is the name used for new messages.
	Signatures       []Signature `json:"signatures,omitempty"`
	DefaultSignature string      `json:"default_signature,omitempty"`
	// AuthBlocked is set after a failed login and stops all further login
	// attempts until the user explicitly unblocks the account (LDAP lockout).
	AuthBlocked bool `json:"auth_blocked,omitempty"`
}

type File struct {
	Accounts []Account `json:"accounts"`
	// Theme is the id of the active theme (see internal/plugin).
	Theme string `json:"theme,omitempty"`
	// Prefs are interface settings (layout, columns, ...). They live here and not in the
	// browser because the address of the local server changes on every start.
	Prefs map[string]string `json:"prefs,omitempty"`
}

// Home returns ~/.lumanet (or $LUMANET_HOME).
func Home() (string, error) {
	l, err := layout.Default()
	return l.Root, err
}

func Load() (*File, error) {
	l, err := layout.Default()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(l.ConfigFile())
	if errors.Is(err, os.ErrNotExist) {
		return &File{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

func (f *File) Save() error {
	l, err := layout.Default()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.Root, 0o700); err != nil {
		return err
	}
	if f.Accounts == nil {
		f.Accounts = []Account{}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	path := l.ConfigFile()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (f *File) Find(name string) *Account {
	for i := range f.Accounts {
		if f.Accounts[i].Name == name {
			return &f.Accounts[i]
		}
	}
	return nil
}

// SMTPAddr returns the outgoing mail host and port with the defaults applied.
func (a Account) SMTPAddr() (string, int) {
	host, port := a.SMTPHost, a.SMTPPort
	if host == "" {
		host = a.Host
	}
	if port == 0 {
		port = 465
	}
	return host, port
}

func (f *File) Remove(name string) bool {
	for i := range f.Accounts {
		if f.Accounts[i].Name == name {
			f.Accounts = append(f.Accounts[:i], f.Accounts[i+1:]...)
			return true
		}
	}
	return false
}

func (f *File) Upsert(a Account) {
	if cur := f.Find(a.Name); cur != nil {
		*cur = a
		return
	}
	f.Accounts = append(f.Accounts, a)
}

var envUnsafe = regexp.MustCompile(`[^A-Z0-9]`)

// Password returns the stored password. LUMANET_PASSWORD_<NAME> overrides the
// OS keyring for headless use.
func Password(name string) (string, error) {
	if v := os.Getenv("LUMANET_PASSWORD_" + envUnsafe.ReplaceAllString(strings.ToUpper(name), "_")); v != "" {
		return v, nil
	}
	return keyring.Get(keyringService, name)
}

func SetPassword(name, password string) error {
	return keyring.Set(keyringService, name, password)
}

func DeletePassword(name string) error {
	if err := keyring.Delete(keyringService, name); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return err
	}
	return nil
}
