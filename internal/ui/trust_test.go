// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"strings"
	"testing"
)

func TestTrustedDomainsParsing(t *testing.T) {
	got := trustedDomains(map[string]string{trustPref: "Example.com\n*.cdn.test, bad domain;\nlocalhost\nEXAMPLE.com\nx_y.org\n"})
	if strings.Join(got, "|") != "example.com|cdn.test" {
		t.Fatalf("got %v", got)
	}
	if !domainTrusted("img.example.com", got) || domainTrusted("badexample.com", got) || !domainTrusted("cdn.test", got) {
		t.Error("subdomain matching is wrong")
	}
}

func TestImageSources(t *testing.T) {
	trusted := []string{"example.com"}
	cases := []struct {
		name, mode, state string
		remote            []string
		sender            string
		csp               string
	}{
		{"nothing remote", "", imagesBlocked, nil, "", "data:"},
		{"blocked by default", "", imagesBlocked, []string{"track.net"}, "a.org", "data:"},
		{"reader shows all", "all", imagesAll, []string{"track.net"}, "a.org", "data: https: http:"},
		{"reader hides although trusted", "none", imagesBlocked, []string{"img.example.com"}, "example.com", "data:"},
		{"trusted sender", "", imagesSender, []string{"track.net"}, "mail.example.com", "data: https: http:"},
		{"all hosts trusted", "", imagesTrusted, []string{"img.example.com"}, "a.org", "data: https://img.example.com http://img.example.com"},
		{"some hosts trusted", "", imagesPartial, []string{"img.example.com", "track.net"}, "a.org", "data: https://img.example.com http://img.example.com"},
	}
	for _, c := range cases {
		csp, state := imageSources(c.mode, c.remote, trusted, c.sender)
		if csp != c.csp || state != c.state {
			t.Errorf("%s: got %q %q, want %q %q", c.name, csp, state, c.csp, c.state)
		}
	}
}

func TestFrameDocumentImagesPolicy(t *testing.T) {
	d := FrameDocumentImages("<b>x</b>", "data: https://a.example")
	if !strings.Contains(d, "img-src data: https://a.example;") || !strings.Contains(d, "default-src 'none'") {
		t.Fatal(d)
	}
	if !strings.Contains(FrameDocument("x"), "img-src data:;") {
		t.Fatal("the default frame must block remote images")
	}
}

func TestRenderMessageRecipientsAndRemoteDomains(t *testing.T) {
	raw := "From: Ana <ana@News.Example.org>\r\nTo: a@x.org, \"B, Bob\" <b@x.org>, c@x.org, d@x.org, e@x.org\r\nCc: f@x.org\r\nSubject: s\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n\r\n" +
		`<img src="https://Img.Example.org/a.png"><div style="background:url('http://cdn.other.net/x.jpg')"></div><img src="data:image/png;base64,AAAA"><img src="https://img.example.org/b.png">`
	b, err := RenderMessage([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.ToList) != 5 || b.ToList[1] != `"B, Bob" <b@x.org>` || len(b.CcList) != 1 {
		t.Errorf("recipients: %q %q", b.ToList, b.CcList)
	}
	if b.FromDomain != "news.example.org" {
		t.Errorf("from domain %q", b.FromDomain)
	}
	if strings.Join(b.RemoteDomains, "|") != "img.example.org|cdn.other.net" || !b.RemoteContent {
		t.Errorf("remote domains %q", b.RemoteDomains)
	}
}

func TestInviteEndpointRefusesInDemoMode(t *testing.T) {
	h := newHarness(t)
	h.login()
	if code := h.postJSON("/api/messages/1/invite", `{"index":0,"response":"accepted","account":"store","calendar":"/c/"}`, nil); code != 400 {
		t.Fatalf("demo mode must not save or send: %d", code)
	}
}
