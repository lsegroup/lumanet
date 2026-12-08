// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"net/http"
	"strconv"

	"lse.group/lumanet/internal/config"
)

// handleFrame serves the HTML of one message as its own document. A message
// embedded with srcdoc would inherit the strict image policy of the page and
// could never load a remote image; a document with its own policy header
// follows exactly the image rules chosen for that message.
func (s *Server) handleFrame(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, 400, "bad id")
		return
	}
	if _, err := s.ws.Mail.Get(id); err != nil {
		fail(w, 404, "no such message")
		return
	}
	raw, err := s.ws.ReadMessage(id)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	body, err := RenderMessage(raw)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	var trusted []string
	if cfg, _ := config.Load(); cfg != nil {
		trusted = append(trustedDomains(cfg.Prefs), ownDomains(cfg.Accounts)...)
	}
	csp, _ := imageSources(r.URL.Query().Get("images"), body.RemoteDomains, trusted, body.FromDomain)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src "+csp+"; style-src 'unsafe-inline'; font-src data:; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	w.Write([]byte(FrameDocumentImages(body.HTML, csp)))
}
