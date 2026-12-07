// SPDX-License-Identifier: Apache-2.0

package appwindow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindPrefersOrderAndHonoursExplicit(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"brave", "chromium"} {
		os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"), 0o755)
	}
	t.Setenv("PATH", dir)
	got, err := Find("linux", "")
	if err != nil || filepath.Base(got) != "chromium" {
		t.Fatalf("chromium comes before brave, got %q %v", got, err)
	}
	if got, _ := Find("linux", "brave"); filepath.Base(got) != "brave" {
		t.Fatalf("explicit choice: %q", got)
	}
	if _, err := Find("linux", "nothing-like-this"); err == nil {
		t.Fatal("a missing explicit browser must be an error")
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := Find("linux", ""); err == nil || !strings.Contains(err.Error(), "no Edge") {
		t.Fatalf("no browser: %v", err)
	}
}

func TestSnapBrowsersGetAProfileTheyCanWrite(t *testing.T) {
	if got := ProfileDir("/snap/bin/chromium", "/home/u", "/home/u/.lumanet"); got != "/home/u/snap/chromium/common/lumanet-window" {
		t.Fatalf("snap profile: %s", got)
	}
	if got := ProfileDir("/usr/bin/google-chrome", "/home/u", "/home/u/.lumanet"); got != "/home/u/.lumanet/window" {
		t.Fatalf("normal profile: %s", got)
	}
}

func TestArgsMakeAnAppWindow(t *testing.T) {
	a := strings.Join(Args("http://127.0.0.1:1/?t=x", "/p"), " ")
	for _, want := range []string{"--app=http://127.0.0.1:1/?t=x", "--user-data-dir=/p", "--class=lumanet", "--no-first-run"} {
		if !strings.Contains(a, want) {
			t.Fatalf("missing %s in %s", want, a)
		}
	}
}
