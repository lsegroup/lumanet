// SPDX-License-Identifier: Apache-2.0

// Package branding embeds the LSE Group logo. The logo is a trademark of LSE
// Group and is not covered by the Apache-2.0 license of the source code.
package branding

import _ "embed"

// Logo16 is the company logo as a 16x16 PNG.
//
//go:embed lse-logo-16.png
var Logo16 []byte
