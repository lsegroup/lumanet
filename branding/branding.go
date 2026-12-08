// SPDX-License-Identifier: Apache-2.0

// Package branding embeds the LSE Group logo in every size the application
// needs. The logo is a trademark of LSE Group and is not covered by the
// Apache-2.0 license of the source code. The sizes are built from
// lse-logo-source.webp by scripts/make-icons.sh.
package branding

import (
	"embed"
	"strconv"
)

// FS holds lse-logo-<size>.png for every size in Sizes.
//
//go:embed lse-logo-*.png
var FS embed.FS

// Sizes lists the pixel sizes of the square PNG files in FS.
var Sizes = []int{16, 24, 32, 48, 64, 96, 128, 192, 256, 512}

// windowSizes are the sizes handed to the window manager (title bar, task
// switcher, dock); it picks the closest one for each place.
var windowSizes = []int{16, 24, 32, 48, 64, 128, 256}

// Logo returns the PNG for one of Sizes, or nil.
func Logo(size int) []byte {
	b, err := FS.ReadFile(fmtName(size))
	if err != nil {
		return nil
	}
	return b
}

// WindowIcons returns the PNGs for the native window icon list.
func WindowIcons() [][]byte {
	out := make([][]byte, 0, len(windowSizes))
	for _, s := range windowSizes {
		if b := Logo(s); b != nil {
			out = append(out, b)
		}
	}
	return out
}

func fmtName(size int) string { return "lse-logo-" + strconv.Itoa(size) + ".png" }
