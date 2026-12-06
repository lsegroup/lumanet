// SPDX-License-Identifier: Apache-2.0

package dav

import (
	"crypto/tls"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/emersion/go-webdav"

	"lse.group/lumanet/internal/auth"
)

type guardedClient struct {
	inner    *http.Client
	user     string
	password string
	tripped  atomic.Bool
}

// NewHTTPClient returns a Basic-auth HTTP client for CalDAV/CardDAV. The first
// 401 trips it: that request and every later one fail with auth.ErrRejected
// without touching the network, because the server forwards logins to Dovecot
// and LDAP.
func NewHTTPClient(user, password string) webdav.HTTPClient {
	return &guardedClient{
		inner: &http.Client{
			Timeout:   90 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}},
		},
		user:     user,
		password: password,
	}
}

func (g *guardedClient) Do(req *http.Request) (*http.Response, error) {
	if g.tripped.Load() {
		return nil, auth.ErrRejected
	}
	req.SetBasicAuth(g.user, g.password)
	resp, err := g.inner.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		g.tripped.Store(true)
		return nil, auth.ErrRejected
	}
	return resp, nil
}
