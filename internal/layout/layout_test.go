// SPDX-License-Identifier: Apache-2.0

package layout

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeName(t *testing.T) {
	cases := map[string]string{
		"INBOX":            "INBOX",
		"# Divorce Lawyer": "# Divorce Lawyer",
		"a/b":              "a%2Fb",
		`x:y*z?"<>|\`:      "x%3Ay%2Az%3F%22%3C%3E%7C%5C",
		"100%":             "100%25",
		"CON":              "%43ON",
		"nul.txt":          "%6Eul.txt",
		".":                "%2E",
		"..":               ".%2E",
		" lead":            "%20lead",
		"":                 "%EMPTY",
		"trailing.":        "trailing%2E",
	}
	for in, want := range cases {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
	seen := map[string]string{}
	for _, in := range []string{"a/b", "a%2Fb", "a:b", "a%3Ab", "CON", "%43ON", ".", "..", "x.", "x..", " ", "", "%EMPTY"} {
		out := SafeName(in)
		if prev, dup := seen[out]; dup {
			t.Errorf("SafeName collision: %q and %q both -> %q", prev, in, out)
		}
		seen[out] = in
	}
}

func TestMailboxPath(t *testing.T) {
	root := filepath.Join("r", "email")
	if got, want := MailboxPath(root, "INBOX", '/'), filepath.Join(root, "INBOX.mbox"); got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if got, want := MailboxPath(root, "BitCoin/Kraken", '/'), filepath.Join(root, "BitCoin", "Kraken.mbox"); got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if got := MailboxPath(root, "a.b", '.'); !strings.HasSuffix(got, filepath.Join("a", "b.mbox")) {
		t.Errorf("dot delimiter: %q", got)
	}
}

func TestUnescapeReversesSafeName(t *testing.T) {
	for _, in := range []string{"INBOX", "a/b", "100%", "x:y*z", "CON", "..", ".", " lead", "trail.", "a%2Fb", "München/Büro", "uuid@host.ics"} {
		if got := Unescape(SafeName(in)); got != in {
			t.Errorf("Unescape(SafeName(%q)) = %q", in, got)
		}
	}
}
