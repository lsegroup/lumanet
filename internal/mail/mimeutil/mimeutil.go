// SPDX-License-Identifier: Apache-2.0

// Package mimeutil answers questions about a message's structure.
package mimeutil

import (
	"bytes"
	"io"
	"strings"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset"
)

// HasAttachment reports whether a message carries a real attachment: a part
// marked as attachment, or a named file, or a forwarded message. Inline images
// referenced from the HTML body, signatures and delivery reports do not count.
func HasAttachment(raw []byte) bool {
	e, err := message.Read(bytes.NewReader(raw))
	if e == nil || (err != nil && !message.IsUnknownCharset(err)) {
		return false
	}
	return walk(e, 0)
}

func walk(e *message.Entity, depth int) bool {
	mr := e.MultipartReader()
	if mr == nil || depth > 8 {
		return false
	}
	for {
		p, err := mr.NextPart()
		if err == io.EOF || err != nil && !message.IsUnknownCharset(err) {
			return false
		}
		if p == nil {
			continue
		}
		if isAttachment(p.Header) || walk(p, depth+1) {
			return true
		}
	}
}

func isAttachment(h message.Header) bool {
	ct, ctParams, _ := h.ContentType()
	ct = strings.ToLower(ct)
	if strings.HasPrefix(ct, "multipart/") {
		return false
	}
	disp, dParams, _ := h.ContentDisposition()
	name := dParams["filename"]
	if name == "" {
		name = ctParams["name"]
	}
	switch {
	case disp == "attachment":
		return true
	case ct == "application/pgp-signature", ct == "application/pkcs7-signature", ct == "application/x-pkcs7-signature",
		ct == "message/delivery-status", ct == "message/disposition-notification", ct == "text/rfc822-headers":
		return false
	case strings.HasPrefix(ct, "text/") && name == "":
		return false
	case strings.HasPrefix(ct, "image/") && h.Get("Content-Id") != "":
		return false // embedded in the HTML body
	case disp == "inline" && name == "":
		return false
	default:
		return name != "" || !strings.HasPrefix(ct, "text/")
	}
}
