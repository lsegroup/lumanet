// SPDX-License-Identifier: Apache-2.0

package branding

import (
	"bytes"
	"image/png"
	"testing"
)

func TestEverySizeIsPresentAndTransparent(t *testing.T) {
	for _, s := range Sizes {
		b := Logo(s)
		if b == nil {
			t.Fatalf("no logo for %d", s)
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%d: %v", s, err)
		}
		if got := img.Bounds().Dx(); got != s || img.Bounds().Dy() != s {
			t.Errorf("lse-logo-%d.png is %dx%d", s, got, img.Bounds().Dy())
		}
		if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
			t.Errorf("%d: corner is not transparent", s)
		}
	}
}

func TestWindowIcons(t *testing.T) {
	if n := len(WindowIcons()); n != len(windowSizes) {
		t.Fatalf("got %d window icons, want %d", n, len(windowSizes))
	}
	if Logo(17) != nil {
		t.Error("Logo(17) must be nil")
	}
}
