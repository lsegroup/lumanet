// SPDX-License-Identifier: Apache-2.0

// Package appwindow opens lumanet in its own application window: the browser
// engine of Edge, Chrome, Chromium or Brave in "app mode" (no address bar, no
// tabs, no browser menus), with a private profile so it is a separate program
// in the task bar. Closing the window ends the program.
package appwindow

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Candidates lists browser programs to try, best first, for an operating system.
func Candidates(goos string) []string {
	switch goos {
	case "windows":
		pf, pf86, local := os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LocalAppData")
		var out []string
		for _, base := range []string{pf86, pf, local} {
			if base == "" {
				continue
			}
			out = append(out,
				filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"),
				filepath.Join(base, "BraveSoftware", "Brave-Browser", "Application", "brave.exe"),
				filepath.Join(base, "Chromium", "Application", "chrome.exe"))
		}
		return out
	case "darwin":
		return []string{
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
	}
	return []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "microsoft-edge-stable", "brave-browser", "brave"}
}

// Find returns the first usable browser. An explicit path or name wins.
func Find(goos, explicit string) (string, error) {
	if explicit != "" {
		if p, err := exec.LookPath(explicit); err == nil {
			return p, nil
		}
		return "", errors.New("browser not found: " + explicit)
	}
	for _, c := range Candidates(goos) {
		if filepath.IsAbs(c) {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c, nil
			}
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no Edge, Chrome, Chromium or Brave was found")
}

// ProfileDir picks a private profile folder. Snap-packaged browsers cannot
// write to hidden folders in the home directory, so they get a folder inside
// their own snap data.
func ProfileDir(browser, home, root string) string {
	if strings.HasPrefix(browser, "/snap/") || strings.Contains(browser, "/snap/bin/") {
		name := filepath.Base(browser)
		if name == "brave" {
			name = "brave"
		}
		return filepath.Join(home, "snap", name, "common", "lumanet-window")
	}
	return filepath.Join(root, "window")
}

// Args are the command line arguments for an application window.
func Args(url, profile string) []string {
	return []string{
		"--app=" + url,
		"--user-data-dir=" + profile,
		"--class=lumanet",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-sync",
		"--disable-features=Translate,MediaRouter",
		"--window-size=1400,900",
	}
}

// Window is a running application window.
type Window struct{ cmd *exec.Cmd }

// Open starts the window. Wait blocks until the user closes it.
func Open(browser, url, profile string) (*Window, error) {
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return nil, err
	}
	cmd := exec.Command(browser, Args(url, profile)...)
	prepare(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &Window{cmd: cmd}, nil
}

func (w *Window) Wait() error { return w.cmd.Wait() }

// Close ends the window and everything the browser started.
func (w *Window) Close() {
	if w.cmd.Process != nil {
		killTree(w.cmd)
	}
}

var _ = runtime.GOOS
