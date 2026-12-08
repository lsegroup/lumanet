// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"regexp"
	"strings"

	"lse.group/lumanet/internal/config"
)

// trustPref is the preference that holds the trusted sources, one domain per line.
const trustPref = "trustedSources"

var domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// trustedDomains parses the stored list; entries that are not plain domains are dropped.
func trustedDomains(prefs map[string]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(prefs[trustPref], func(r rune) bool { return r == '\n' || r == ',' || r == ' ' || r == ';' }) {
		d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(f)), "*.")
		if domainRe.MatchString(d) && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

// domainTrusted reports whether d is a trusted domain or a subdomain of one.
func domainTrusted(d string, trusted []string) bool {
	for _, t := range trusted {
		if d == t || strings.HasSuffix(d, "."+t) {
			return true
		}
	}
	return false
}

// Image states reported to the interface.
const (
	imagesBlocked = "blocked"
	imagesPartial = "partial" // only images from trusted domains load
	imagesTrusted = "trusted" // every remote domain of the message is trusted
	imagesSender  = "sender"  // the sender's domain is trusted
	imagesAll     = "all"     // the reader chose to show them
)

// imageSources decides which remote images a message may load and returns the
// Content-Security-Policy img-src value and the state. mode is "all" (show
// everything), "none" (show nothing) or "" (follow the trusted list).
func imageSources(mode string, remote, trusted []string, sender string) (csp, state string) {
	switch {
	case mode == "none" || len(remote) == 0:
		return "data:", imagesBlocked
	case mode == "all":
		return "data: https: http:", imagesAll
	case sender != "" && domainTrusted(sender, trusted):
		return "data: https: http:", imagesSender
	}
	hosts := []string{"data:"}
	for _, d := range remote {
		if domainTrusted(d, trusted) {
			hosts = append(hosts, "https://"+d, "http://"+d)
		}
	}
	switch {
	case len(hosts) == 1:
		return "data:", imagesBlocked
	case len(hosts) == 1+2*len(remote):
		return strings.Join(hosts, " "), imagesTrusted
	}
	return strings.Join(hosts, " "), imagesPartial
}

// ownDomains are the domains of the user's own accounts; they are always trusted.
func ownDomains(accounts []config.Account) []string {
	var out []string
	seen := map[string]bool{}
	for _, a := range accounts {
		d := strings.ToLower(a.Email[strings.LastIndex(a.Email, "@")+1:])
		if domainRe.MatchString(d) && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}
