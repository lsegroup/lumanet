// SPDX-License-Identifier: Apache-2.0

// Package version holds the product identity shown in the About dialog.
package version

// Version can be overridden at build time:
//
//	go build -ldflags "-X lse.group/lumanet/internal/version.Version=0.2.0"
var Version = "0.1.0"

const (
	Name      = "lumanet"
	Tagline   = "Enterprise workspace: mail, calendar and address book"
	Copyright = "Copyright © 2026 LSE Group"
	URL       = "https://lumanet.info"
	License   = "Apache License 2.0"
)
