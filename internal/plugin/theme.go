// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
)

// ThemeSchema is the version of the theme.json format.
const ThemeSchema = 1

// Roles are the fixed color roles every theme must define. The UI only ever
// refers to roles, never to literal colors, so a theme restyles the whole
// application identically on every operating system.
var Roles = []string{
	"background", "surface", "surfaceAlt", "border",
	"text", "textMuted", "accent", "accentText", "link",
	"success", "warning", "danger",
	"selection", "selectionText", "unread", "starred",
}

type Theme struct {
	Schema int               `json:"schema"`
	Name   string            `json:"name"`
	Base   string            `json:"base"` // "light" or "dark": which built-in widgets/scrollbars to assume
	Colors map[string]string `json:"colors"`
}

// ParseTheme reads and validates a theme.json document.
func ParseTheme(r io.Reader) (*Theme, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var t Theme
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("theme.json: %w", err)
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	return &t, nil
}

func (t *Theme) Validate() error {
	var errs []string
	if t.Schema != ThemeSchema {
		errs = append(errs, fmt.Sprintf("schema must be %d", ThemeSchema))
	}
	if strings.TrimSpace(t.Name) == "" {
		errs = append(errs, "name is required")
	}
	if t.Base != "light" && t.Base != "dark" {
		errs = append(errs, `base must be "light" or "dark"`)
	}
	known := map[string]bool{}
	for _, r := range Roles {
		known[r] = true
		v, ok := t.Colors[r]
		if !ok {
			errs = append(errs, "missing color role "+r)
			continue
		}
		if _, err := parseColor(v); err != nil {
			errs = append(errs, fmt.Sprintf("color %s: %v", r, err))
		}
	}
	var extra []string
	for k := range t.Colors {
		if !known[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		errs = append(errs, "unknown color role "+k)
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid theme: %s", strings.Join(errs, "; "))
	}
	return nil
}

type rgb struct{ r, g, b uint8 }

func parseColor(s string) (rgb, error) {
	if len(s) != 7 && len(s) != 9 || s[0] != '#' {
		return rgb{}, fmt.Errorf("%q is not #rrggbb or #rrggbbaa", s)
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return rgb{}, fmt.Errorf("%q is not a hex color", s)
	}
	if len(s) == 9 {
		v >>= 8
	}
	return rgb{uint8(v >> 16), uint8(v >> 8), uint8(v)}, nil
}

func luminance(c rgb) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.r) + 0.7152*lin(c.g) + 0.0722*lin(c.b)
}

// Contrast is the WCAG contrast ratio of two colors (1 to 21).
func Contrast(a, b string) float64 {
	ca, err1 := parseColor(a)
	cb, err2 := parseColor(b)
	if err1 != nil || err2 != nil {
		return 0
	}
	la, lb := luminance(ca), luminance(cb)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

var contrastRules = []struct {
	fg, bg string
	min    float64
}{
	{"text", "background", 4.5}, {"text", "surface", 4.5},
	{"textMuted", "background", 4.5}, {"link", "background", 4.5},
	{"accentText", "accent", 4.5}, {"selectionText", "selection", 4.5},
	{"danger", "background", 3}, {"success", "background", 3}, {"warning", "background", 3},
}

// Warnings lists readability problems (WCAG AA). They do not make a theme invalid.
func (t *Theme) Warnings() []string {
	var out []string
	for _, r := range contrastRules {
		if c := Contrast(t.Colors[r.fg], t.Colors[r.bg]); c < r.min {
			out = append(out, fmt.Sprintf("low contrast %.1f:1 (want %.1f) for %s on %s", c, r.min, r.fg, r.bg))
		}
	}
	return out
}

// CSS renders the theme as CSS custom properties (--lm-<role>) for the UI.
func (t *Theme) CSS() string {
	var b strings.Builder
	fmt.Fprintf(&b, ":root {\n  color-scheme: %s;\n", t.Base)
	for _, r := range Roles {
		fmt.Fprintf(&b, "  --lm-%s: %s;\n", strings.ToLower(camelToKebab(r)), t.Colors[r])
	}
	b.WriteString("}\n")
	return b.String()
}

func camelToKebab(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r + 32)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
