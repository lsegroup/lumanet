// SPDX-License-Identifier: Apache-2.0

// Package layout defines where lumanet keeps its data. Everything lives in the
// home folder of the OS user:
//
//	~/.lumanet/
//	  config.json           accounts (no passwords) and settings
//	  index.db              derived search cache, safe to delete, rebuilt by `lumanet reindex`
//	  themes/, plugins/     user plugins
//	  <account>/
//	    email/              one mbox file per folder (mboxrd)
//	    addressbook/<book>/ one .vcf per contact
//	    calendar/<cal>/     one .ics per event
package layout

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Layout struct{ Root string }

// Default returns ~/.lumanet, or $LUMANET_HOME when set.
func Default() (Layout, error) {
	if h := os.Getenv("LUMANET_HOME"); h != "" {
		return Layout{Root: h}, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Layout{}, err
	}
	return Layout{Root: filepath.Join(home, ".lumanet")}, nil
}

func (l Layout) ConfigFile() string { return filepath.Join(l.Root, "config.json") }
func (l Layout) IndexDB() string    { return filepath.Join(l.Root, "index.db") }
func (l Layout) ThemesDir() string  { return filepath.Join(l.Root, "themes") }
func (l Layout) PluginsDir() string { return filepath.Join(l.Root, "plugins") }

func (l Layout) Account(name string) string     { return filepath.Join(l.Root, SafeName(name)) }
func (l Layout) Email(name string) string       { return filepath.Join(l.Account(name), "email") }
func (l Layout) Addressbook(name string) string { return filepath.Join(l.Account(name), "addressbook") }
func (l Layout) Calendar(name string) string    { return filepath.Join(l.Account(name), "calendar") }

// Ensure creates the root and the three folders of an account (mode 0700).
func (l Layout) Ensure(account string) error {
	for _, d := range []string{l.Email(account), l.Addressbook(account), l.Calendar(account), l.ThemesDir(), l.PluginsDir()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

var windowsReserved = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// SafeName turns any server-side name into one path component that is valid
// on Linux, macOS and Windows. Characters outside the safe set are
// percent-encoded, so distinct names never collide.
func SafeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f, strings.ContainsRune(`<>:"/\|?*%`, r):
			fmt.Fprintf(&b, "%%%02X", r)
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "" {
		return "%EMPTY"
	}
	if last := out[len(out)-1]; last == '.' || last == ' ' {
		out = out[:len(out)-1] + fmt.Sprintf("%%%02X", last)
	}
	if out[0] == ' ' {
		out = "%20" + out[1:]
	}
	if base, _, _ := strings.Cut(out, "."); windowsReserved[strings.ToUpper(base)] {
		return "%" + fmt.Sprintf("%02X", out[0]) + out[1:]
	}
	return out
}

// MailboxPath maps an IMAP folder to its mbox file. Hierarchy becomes
// directories and every folder is a "<name>.mbox" file next to a directory of
// its children: "BitCoin/Kraken" -> email/BitCoin/Kraken.mbox, and BitCoin
// itself is email/BitCoin.mbox.
func MailboxPath(emailDir, folder string, delim rune) string {
	parts := []string{folder}
	if delim != 0 {
		parts = strings.Split(folder, string(delim))
	}
	path := emailDir
	for i, p := range parts {
		if i == len(parts)-1 {
			path = filepath.Join(path, SafeName(p)+".mbox")
		} else {
			path = filepath.Join(path, SafeName(p))
		}
	}
	return path
}

// Unescape reverses SafeName.
func Unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
