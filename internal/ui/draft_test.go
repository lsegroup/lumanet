// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"strings"
	"testing"

	"lse.group/lumanet/internal/config"
)

func TestEmbedBrandImages(t *testing.T) {
	in := `<img src="/brand/lse-logo-256.png"><img src="/brand/lse-logo-256.png"><img src="/brand/lse-logo-24.png"><img src="/brand/../secret.png"><img src="https://x.org/a.png">`
	out, inline := embedBrandImages(in)
	if len(inline) != 2 || inline[0].CID != "lse-logo-256.png@lumanet" || len(inline[0].Data) == 0 {
		t.Fatalf("inline %+v", inline)
	}
	if strings.Count(out, `src="cid:lse-logo-256.png@lumanet"`) != 2 || !strings.Contains(out, `src="/brand/../secret.png"`) || !strings.Contains(out, "https://x.org/a.png") {
		t.Errorf("out %s", out)
	}
	if _, none := embedBrandImages(`<img src="/brand/lse-logo-999.png">`); len(none) != 0 {
		t.Error("an unknown size must not be embedded")
	}
}

func TestOwnDomainsAreTrusted(t *testing.T) {
	got := ownDomains([]config.Account{{Email: "Olaf@LumaNet.info"}, {Email: "a@lumanet.info"}, {Email: "broken"}})
	if len(got) != 1 || got[0] != "lumanet.info" {
		t.Fatalf("got %v", got)
	}
	if !domainTrusted("blog.lumanet.info", got) {
		t.Error("subdomains of an own domain are trusted too")
	}
}
