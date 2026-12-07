// SPDX-License-Identifier: Apache-2.0

package dav

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/url"
	"strings"
	"sync"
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

// Username returns the login name of a client made by NewHTTPClient.
func Username(hc webdav.HTTPClient) string {
	if g, ok := hc.(*guardedClient); ok {
		return g.user
	}
	return ""
}

// Principal finds the user's principal path. Servers that only allow access to
// each user's own folder (Radicale with a per-user rights file) answer 403 or
// 404 for the root lookup; then the principal is the user's own folder under
// the DAV address, e.g. /radicale/<user>/.
var (
	principalMu    sync.Mutex
	principalCache = map[string]string{} // davURL + user -> principal found by the fallback
)

func Principal(ctx context.Context, hc webdav.HTTPClient, davURL string, find func(context.Context) (string, error)) (string, error) {
	user := Username(hc)
	key := davURL + "\x00" + user
	principalMu.Lock()
	cached, ok := principalCache[key]
	principalMu.Unlock()
	if ok { // the server forbids the root lookup: do not ask again
		return cached, nil
	}
	p, err := find(ctx)
	if err == nil {
		return p, nil
	}
	msg := err.Error()
	if !strings.Contains(msg, "403") && !strings.Contains(msg, "404") {
		return "", err
	}
	u, perr := url.Parse(davURL)
	if perr != nil || user == "" {
		return "", err
	}
	p = strings.TrimSuffix(u.Path, "/") + "/" + url.PathEscape(user) + "/"
	principalMu.Lock()
	principalCache[key] = p
	principalMu.Unlock()
	return p, nil
}
