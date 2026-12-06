// SPDX-License-Identifier: Apache-2.0

// Package discover finds a user's mail, calendar and contacts servers from
// their email address, so nobody has to know what IMAP, SMTP or a port is.
//
// It never logs in. Every server it reports was only greeted (TLS handshake
// and the first protocol line, or an unauthenticated OPTIONS request), because
// a failed login counts toward an account lockout.
//
// Order of preference: an administrator's policy file, Mozilla autoconfig,
// DNS SRV records (RFC 6186), then the mail exchanger and common host names.
package discover

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Result struct {
	Email        string   `json:"email"`
	IMAPHost     string   `json:"imapHost"`
	IMAPPort     int      `json:"imapPort"`
	IMAPVerified bool     `json:"imapVerified"`
	SMTPHost     string   `json:"smtpHost"`
	SMTPPort     int      `json:"smtpPort"`
	SMTPVerified bool     `json:"smtpVerified"`
	DAVURL       string   `json:"davUrl"`
	DAVVerified  bool     `json:"davVerified"`
	Source       string   `json:"source"` // policy, autoconfig, srv, mx or guess
	Notes        []string `json:"notes"`
}

// Resolver holds the network access; tests replace the fields.
type Resolver struct {
	LookupSRV func(service, proto, name string) (string, []*net.SRV, error)
	LookupMX  func(name string) ([]*net.MX, error)
	HTTP      *http.Client
	TLS       *tls.Config // nil means normal certificate checking
	Timeout   time.Duration
	// PolicyFiles are JSON files {"example.org": {"imap": "host:993", "smtp": "host:465", "dav": "https://..."}}.
	PolicyFiles []string
	// Default ports and DAV port override, replaced in tests.
	IMAPPort, SMTPPort, DAVPort int
}

func Default(policyFiles ...string) *Resolver {
	r := &Resolver{
		LookupSRV:   net.LookupSRV,
		LookupMX:    net.LookupMX,
		Timeout:     5 * time.Second,
		PolicyFiles: policyFiles,
		IMAPPort:    993,
		SMTPPort:    465,
	}
	r.HTTP = r.client()
	return r
}

func (r *Resolver) client() *http.Client {
	return &http.Client{
		Timeout:   r.Timeout,
		Transport: &http.Transport{TLSClientConfig: r.tlsConfig("")},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) > 4 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

func (r *Resolver) tlsConfig(host string) *tls.Config {
	var c *tls.Config
	if r.TLS != nil {
		c = r.TLS.Clone()
	} else {
		c = &tls.Config{}
	}
	c.MinVersion = tls.VersionTLS12
	if host != "" {
		c.ServerName = host
	}
	return c
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)

func splitEmail(email string) (local, domain string, err error) {
	email = strings.TrimSpace(email)
	i := strings.LastIndex(email, "@")
	if i < 1 || i == len(email)-1 {
		return "", "", errors.New("Enter a valid email address.")
	}
	local, domain = email[:i], strings.ToLower(email[i+1:])
	if !hostRe.MatchString(domain) || !strings.Contains(domain, ".") {
		return "", "", errors.New("Enter a valid email address.")
	}
	return local, domain, nil
}

type endpoint struct {
	host string
	port int
}

func parseHostPort(s string, def int) (endpoint, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return endpoint{}, false
	}
	host, port := s, def
	if h, p, err := net.SplitHostPort(s); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil {
			return endpoint{}, false
		}
		host, port = h, n
	}
	host = strings.TrimSuffix(host, ".")
	if !hostRe.MatchString(host) || port < 1 || port > 65535 {
		return endpoint{}, false
	}
	return endpoint{host, port}, true
}

// Discover finds the servers for an email address. It returns an error only if
// no mail server could be found; a missing calendar server is not an error.
func (r *Resolver) Discover(ctx context.Context, email string) (Result, error) {
	local, domain, err := splitEmail(email)
	if err != nil {
		return Result{}, err
	}
	res := Result{Email: strings.TrimSpace(email)}
	var imapC, smtpC []endpoint
	var dav string
	note := func(f string, a ...any) { res.Notes = append(res.Notes, fmt.Sprintf(f, a...)) }
	source := ""
	use := func(s string) {
		if source == "" {
			source = s
		}
	}

	// 1. administrator policy
	if p, ok := r.policy(domain); ok {
		if e, ok := parseHostPort(p.IMAP, r.IMAPPort); ok {
			imapC = append(imapC, e)
			use("policy")
		}
		if e, ok := parseHostPort(p.SMTP, r.SMTPPort); ok {
			smtpC = append(smtpC, e)
		}
		dav = p.DAV
	}

	// 2. Mozilla autoconfig (only a real <clientConfig> document counts)
	if len(imapC) == 0 {
		if ac, ok := r.autoconfig(ctx, local, domain); ok {
			if e, ok := parseHostPort(fmt.Sprintf("%s:%d", ac.imapHost, ac.imapPort), r.IMAPPort); ok {
				imapC = append(imapC, e)
				use("autoconfig")
			}
			if e, ok := parseHostPort(fmt.Sprintf("%s:%d", ac.smtpHost, ac.smtpPort), r.SMTPPort); ok && ac.smtpHost != "" {
				smtpC = append(smtpC, e)
			}
		}
	}

	// 3. SRV records
	if len(imapC) == 0 {
		for _, e := range r.srv("imaps", domain) {
			imapC = append(imapC, e)
			use("srv")
		}
	}
	if len(smtpC) == 0 {
		smtpC = append(smtpC, r.srv("submissions", domain)...)
	}

	// 4. mail exchanger and common names
	if len(imapC) == 0 {
		if mxs, err := r.LookupMX(domain); err == nil && len(mxs) > 0 {
			sort.Slice(mxs, func(i, j int) bool { return mxs[i].Pref < mxs[j].Pref })
			if e, ok := parseHostPort(mxs[0].Host, r.IMAPPort); ok {
				e.port = r.IMAPPort
				imapC = append(imapC, e)
				use("mx")
			}
		}
		for _, h := range []string{"imap." + domain, "mail." + domain} {
			imapC = append(imapC, endpoint{h, r.IMAPPort})
			use("guess")
		}
	}

	// verify the mail server by its greeting (no login)
	for _, e := range imapC {
		if r.greeting(ctx, e, "* OK", "* PREAUTH") {
			res.IMAPHost, res.IMAPPort, res.IMAPVerified = e.host, e.port, true
			break
		}
	}
	if !res.IMAPVerified {
		return res, errors.New("No mail server was found for " + domain + ". Ask your administrator for the server name and enter it under \"Server settings\".")
	}
	res.Source = source
	note("Mail server %s:%d answered.", res.IMAPHost, res.IMAPPort)

	// outgoing mail: found settings, else the same host, else common names
	if len(smtpC) == 0 {
		smtpC = append(smtpC, endpoint{res.IMAPHost, r.SMTPPort}, endpoint{"smtp." + domain, r.SMTPPort}, endpoint{"mail." + domain, r.SMTPPort})
	}
	for _, e := range smtpC {
		if r.greeting(ctx, e, "220") {
			res.SMTPHost, res.SMTPPort, res.SMTPVerified = e.host, e.port, true
			break
		}
	}
	if res.SMTPVerified {
		note("Outgoing mail server %s:%d answered.", res.SMTPHost, res.SMTPPort)
	} else {
		note("No outgoing mail server was found; you can still read mail.")
	}

	// calendar and contacts
	var cands []string
	if dav != "" {
		cands = append(cands, dav)
	}
	hostPort := res.IMAPHost
	if r.DAVPort != 0 {
		hostPort = net.JoinHostPort(res.IMAPHost, strconv.Itoa(r.DAVPort))
	}
	for _, p := range []string{"/radicale/", "/dav/", "/caldav/", "/remote.php/dav/"} {
		cands = append(cands, "https://"+hostPort+p)
	}
	for _, c := range cands {
		if r.hasDAV(ctx, c) {
			res.DAVURL, res.DAVVerified = c, true
			note("Calendar and contacts server found at %s.", c)
			break
		}
	}
	if !res.DAVVerified {
		note("No calendar and contacts server was found; you can add its address later.")
	}
	return res, nil
}

// greeting opens a TLS connection and checks that the first line starts with
// one of the prefixes. It sends nothing, so it cannot affect any account.
func (r *Resolver) greeting(ctx context.Context, e endpoint, prefixes ...string) bool {
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: r.Timeout}, Config: r.tlsConfig(e.host)}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(e.host, strconv.Itoa(e.port)))
	if err != nil {
		return false
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(r.Timeout))
	line, err := bufio.NewReader(io.LimitReader(conn, 512)).ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	for _, p := range prefixes {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return false
}

// hasDAV asks (without credentials) whether the address speaks CalDAV or CardDAV.
func (r *Resolver) hasDAV(ctx context.Context, base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodOptions, base, nil)
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	d := strings.ToLower(resp.Header.Get("DAV"))
	return strings.Contains(d, "calendar-access") || strings.Contains(d, "addressbook")
}

func (r *Resolver) srv(service, domain string) []endpoint {
	_, recs, err := r.LookupSRV(service, "tcp", domain)
	if err != nil {
		return nil
	}
	sort.Slice(recs, func(i, j int) bool {
		if recs[i].Priority != recs[j].Priority {
			return recs[i].Priority < recs[j].Priority
		}
		return recs[i].Weight > recs[j].Weight
	})
	var out []endpoint
	for _, s := range recs {
		host := strings.TrimSuffix(s.Target, ".")
		if host == "" || host == "." { // RFC 2782: "." means the service is not available
			continue
		}
		if e, ok := parseHostPort(fmt.Sprintf("%s:%d", host, s.Port), 0); ok {
			out = append(out, e)
		}
	}
	return out
}

type policyEntry struct {
	IMAP string `json:"imap"`
	SMTP string `json:"smtp"`
	DAV  string `json:"dav"`
}

func (r *Resolver) policy(domain string) (policyEntry, bool) {
	for _, f := range r.PolicyFiles {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var m map[string]policyEntry
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		for k, v := range m {
			if strings.EqualFold(k, domain) {
				return v, true
			}
		}
	}
	return policyEntry{}, false
}

type autoconfigXML struct {
	XMLName  xml.Name `xml:"clientConfig"`
	Provider struct {
		Incoming []struct {
			Type     string `xml:"type,attr"`
			Hostname string `xml:"hostname"`
			Port     int    `xml:"port"`
			Socket   string `xml:"socketType"`
		} `xml:"incomingServer"`
		Outgoing []struct {
			Hostname string `xml:"hostname"`
			Port     int    `xml:"port"`
			Socket   string `xml:"socketType"`
		} `xml:"outgoingServer"`
	} `xml:"emailProvider"`
}

type autoconfig struct {
	imapHost, smtpHost string
	imapPort, smtpPort int
}

func (r *Resolver) autoconfig(ctx context.Context, local, domain string) (autoconfig, bool) {
	q := "?emailaddress=" + url.QueryEscape(local+"@"+domain)
	for _, u := range []string{
		"https://autoconfig." + domain + "/mail/config-v1.1.xml" + q,
		"https://" + domain + "/.well-known/autoconfig/mail/config-v1.1.xml" + q,
	} {
		cctx, cancel := context.WithTimeout(ctx, r.Timeout)
		req, _ := http.NewRequestWithContext(cctx, http.MethodGet, u, nil)
		resp, err := r.HTTP.Do(req)
		if err != nil {
			cancel()
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
		resp.Body.Close()
		cancel()
		if resp.StatusCode != http.StatusOK {
			continue
		}
		var x autoconfigXML
		if xml.Unmarshal(body, &x) != nil { // a web page returned for every address is not a config
			continue
		}
		subst := strings.NewReplacer("%EMAILADDRESS%", local+"@"+domain, "%EMAILLOCALPART%", local, "%EMAILDOMAIN%", domain)
		var out autoconfig
		for _, in := range x.Provider.Incoming {
			if strings.EqualFold(in.Type, "imap") && strings.EqualFold(in.Socket, "SSL") {
				out.imapHost, out.imapPort = subst.Replace(strings.TrimSpace(in.Hostname)), in.Port
				break
			}
		}
		for _, o := range x.Provider.Outgoing {
			if strings.EqualFold(o.Socket, "SSL") {
				out.smtpHost, out.smtpPort = subst.Replace(strings.TrimSpace(o.Hostname)), o.Port
				break
			}
		}
		if out.imapHost != "" {
			return out, true
		}
	}
	return autoconfig{}, false
}
