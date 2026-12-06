// SPDX-License-Identifier: Apache-2.0

// Package plugin discovers lumanet plugins. A plugin is a folder with a
// plugin.json manifest, either built into the binary or installed under
// ~/.lumanet/plugins/<id>/. The first plugin type is "theme": pure JSON data,
// no code is ever executed.
package plugin

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
)

// APIVersion is the plugin manifest version this build understands.
const APIVersion = 1

type Type string

const TypeTheme Type = "theme"

type Manifest struct {
	API     int    `json:"api"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Type    Type   `json:"type"`
	Author  string `json:"author,omitempty"`
	License string `json:"license,omitempty"`
	Theme   string `json:"theme,omitempty"` // theme file, relative to the plugin folder
}

type Plugin struct {
	Manifest
	Builtin bool
	fsys    fs.FS // rooted at the plugin folder
	Dir     string
}

//go:embed builtin
var builtinFS embed.FS

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func (m Manifest) validate() error {
	var errs []string
	if m.API != APIVersion {
		errs = append(errs, fmt.Sprintf("api must be %d", APIVersion))
	}
	if !idRe.MatchString(m.ID) {
		errs = append(errs, "id must be lowercase letters, digits, . _ - (max 64)")
	}
	if strings.TrimSpace(m.Name) == "" {
		errs = append(errs, "name is required")
	}
	if strings.TrimSpace(m.Version) == "" {
		errs = append(errs, "version is required")
	}
	switch m.Type {
	case TypeTheme:
		if m.Theme == "" {
			errs = append(errs, `type "theme" needs a "theme" file`)
		} else if p := path.Clean(m.Theme); strings.HasPrefix(p, "..") || path.IsAbs(p) || strings.Contains(m.Theme, `\`) {
			errs = append(errs, "theme must be a relative path inside the plugin folder")
		}
	default:
		errs = append(errs, fmt.Sprintf("unknown plugin type %q", m.Type))
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func readManifest(fsys fs.FS) (Manifest, error) {
	var m Manifest
	b, err := fs.ReadFile(fsys, "plugin.json")
	if err != nil {
		return m, err
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return m, fmt.Errorf("plugin.json: %w", err)
	}
	return m, m.validate()
}

// Discover returns the built-in plugins followed by the ones installed in
// userDir. Broken or duplicate plugins are reported in errs and skipped, so
// one bad plugin never prevents the application from starting.
func Discover(userDir string) (plugins []Plugin, errs []error) {
	seen := map[string]bool{}
	add := func(p Plugin) {
		if seen[p.ID] {
			errs = append(errs, fmt.Errorf("plugin %q (%s): duplicate id, skipped", p.ID, p.Dir))
			return
		}
		seen[p.ID] = true
		plugins = append(plugins, p)
	}

	entries, _ := fs.ReadDir(builtinFS, "builtin")
	for _, e := range entries {
		sub, _ := fs.Sub(builtinFS, path.Join("builtin", e.Name()))
		m, err := readManifest(sub)
		if err != nil {
			errs = append(errs, fmt.Errorf("builtin %s: %w", e.Name(), err))
			continue
		}
		add(Plugin{Manifest: m, Builtin: true, fsys: sub, Dir: "builtin/" + e.Name()})
	}

	if userDir == "" {
		return
	}
	dirs, err := os.ReadDir(userDir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
		return
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name() < dirs[j].Name() })
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		full := userDir + string(os.PathSeparator) + d.Name()
		sub := os.DirFS(full)
		m, err := readManifest(sub)
		if err != nil {
			errs = append(errs, fmt.Errorf("plugin %s: %w", d.Name(), err))
			continue
		}
		add(Plugin{Manifest: m, fsys: sub, Dir: full})
	}
	return
}

// LoadTheme reads and validates the theme of a theme plugin.
func (p Plugin) LoadTheme() (*Theme, error) {
	if p.Type != TypeTheme {
		return nil, fmt.Errorf("plugin %q is a %q plugin, not a theme", p.ID, p.Type)
	}
	f, err := p.fsys.Open(path.Clean(p.Theme))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseTheme(f)
}

// Themes returns every loadable theme by plugin id, with the errors of the ones that are not.
func Themes(plugins []Plugin) (map[string]*Theme, []error) {
	out := map[string]*Theme{}
	var errs []error
	for _, p := range plugins {
		if p.Type != TypeTheme {
			continue
		}
		t, err := p.LoadTheme()
		if err != nil {
			errs = append(errs, fmt.Errorf("theme plugin %q: %w", p.ID, err))
			continue
		}
		out[p.ID] = t
	}
	return out, errs
}

// LoadDir loads one plugin folder, for validating a plugin before installing it.
func LoadDir(dir string) (Plugin, error) {
	sub := os.DirFS(dir)
	m, err := readManifest(sub)
	if err != nil {
		return Plugin{}, err
	}
	return Plugin{Manifest: m, fsys: sub, Dir: dir}, nil
}
