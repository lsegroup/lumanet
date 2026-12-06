// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinThemesAreValidAndReadable(t *testing.T) {
	plugins, errs := Discover("")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	themes, errs := Themes(plugins)
	if len(errs) > 0 || len(themes) != 2 {
		t.Fatalf("themes=%d errs=%v", len(themes), errs)
	}
	for id, th := range themes {
		if w := th.Warnings(); len(w) > 0 {
			t.Errorf("built-in theme %s has contrast warnings: %v", id, w)
		}
	}
	if css := themes["lumanet-dark"].CSS(); !strings.Contains(css, "--lm-surface-alt: #272b34;") || !strings.Contains(css, "color-scheme: dark;") {
		t.Errorf("css:\n%s", css)
	}
}

func writePlugin(t *testing.T, root, name, manifest, theme string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o600)
	if theme != "" {
		os.WriteFile(filepath.Join(dir, "theme.json"), []byte(theme), 0o600)
	}
}

func TestUserPluginsAreIsolatedFromEachOther(t *testing.T) {
	root := t.TempDir()
	good, _ := os.ReadFile("builtin/lumanet-dark/theme.json")
	writePlugin(t, root, "mine", `{"api":1,"id":"mine","name":"Mine","version":"0.1","type":"theme","theme":"theme.json"}`,
		strings.Replace(string(good), `"Lumanet Dark"`, `"Mine"`, 1))
	writePlugin(t, root, "dup", `{"api":1,"id":"lumanet-dark","name":"Dup","version":"1","type":"theme","theme":"theme.json"}`, string(good))
	writePlugin(t, root, "badjson", `{"api":1,`, "")
	writePlugin(t, root, "escape", `{"api":1,"id":"escape","name":"E","version":"1","type":"theme","theme":"../../etc/passwd"}`, "")
	writePlugin(t, root, "badtheme", `{"api":1,"id":"badtheme","name":"B","version":"1","type":"theme","theme":"theme.json"}`,
		`{"schema":1,"name":"B","base":"dark","colors":{"background":"red"}}`)
	writePlugin(t, root, "code", `{"api":1,"id":"code","name":"C","version":"1","type":"exec"}`, "")

	plugins, errs := Discover(root)
	ids := map[string]bool{}
	for _, p := range plugins {
		ids[p.ID] = true
	}
	if !ids["mine"] || !ids["lumanet-light"] || !ids["lumanet-dark"] {
		t.Fatalf("expected builtins and a valid user plugin, got %v", ids)
	}
	if ids["escape"] || ids["code"] || ids["badjson"] {
		t.Fatalf("invalid plugins must be skipped: %v", ids)
	}
	if len(errs) != 4 { // dup, badjson, escape, code
		t.Fatalf("want 4 discovery errors, got %d: %v", len(errs), errs)
	}
	themes, terrs := Themes(plugins)
	if _, ok := themes["mine"]; !ok || len(themes) != 3 || len(terrs) != 1 {
		t.Fatalf("want 3 loadable themes (light, dark, mine) and 1 theme error (badtheme); themes=%d errs=%v", len(themes), terrs)
	}
}

func TestThemeValidation(t *testing.T) {
	_, err := ParseTheme(strings.NewReader(`{"schema":1,"name":"x","base":"dark","colors":{"background":"red","bogus":"#000000"}}`))
	if err == nil || !strings.Contains(err.Error(), "missing color role text") || !strings.Contains(err.Error(), "unknown color role bogus") ||
		!strings.Contains(err.Error(), "not #rrggbb") {
		t.Fatalf("validation error not specific enough: %v", err)
	}
	if _, err := ParseTheme(strings.NewReader(`{"schema":1,"name":"x","base":"dark","colors":{},"extra":1}`)); err == nil {
		t.Fatal("unknown top-level field must be rejected")
	}
	if c := Contrast("#000000", "#ffffff"); c < 20.9 || c > 21.1 {
		t.Fatalf("contrast black/white = %v", c)
	}
}
