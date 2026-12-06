// SPDX-License-Identifier: Apache-2.0

package discover

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	cert   tls.Certificate
	pool   *x509.CertPool
	imap   int
	smtp   int
	web    int
	davHit bool
	acBody string
	acCode int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames:    []string{"autoconfig.example.test", "example.test"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:    x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	leaf, _ := x509.ParseCertificate(der)
	f := &fixture{cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool: x509.NewCertPool()}
	f.pool.AddCert(leaf)
	f.imap = f.banner(t, "* OK [CAPABILITY IMAP4rev1] Dovecot ready.\r\n")
	f.smtp = f.banner(t, "220 mail.example.test ESMTP\r\n")

	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodOptions && r.URL.Path == "/radicale/":
			f.davHit = true
			w.Header().Set("DAV", "1, 2, 3, calendar-access, addressbook")
		case strings.HasSuffix(r.URL.Path, "config-v1.1.xml") || strings.Contains(r.URL.Path, "autoconfig"):
			if f.acCode != 0 {
				w.WriteHeader(f.acCode)
			}
			fmt.Fprint(w, f.acBody)
		default:
			// a single-page app answering every path with 200 and no DAV header
			fmt.Fprint(w, "<!doctype html><title>Welcome</title>")
		}
	}))
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{f.cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	_, p, _ := net.SplitHostPort(ts.Listener.Addr().String())
	fmt.Sscan(p, &f.web)
	return f
}

// banner starts a TLS server that writes one line and closes.
func (f *fixture) banner(t *testing.T, line string) int {
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{f.cert}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { c.Write([]byte(line)); c.Close() }()
		}
	}()
	_, p, _ := net.SplitHostPort(ln.Addr().String())
	var n int
	fmt.Sscan(p, &n)
	return n
}

func (f *fixture) resolver(srv map[string]*net.SRV, policy ...string) *Resolver {
	tlsCfg := &tls.Config{RootCAs: f.pool}
	r := &Resolver{
		LookupSRV: func(service, proto, name string) (string, []*net.SRV, error) {
			if s, ok := srv[service]; ok {
				return "", []*net.SRV{s}, nil
			}
			return "", nil, errors.New("no such record")
		},
		LookupMX:    func(string) ([]*net.MX, error) { return nil, errors.New("no MX") },
		Timeout:     time.Second,
		TLS:         tlsCfg,
		PolicyFiles: policy,
		IMAPPort:    f.imap, SMTPPort: f.smtp, DAVPort: f.web,
	}
	r.HTTP = &http.Client{
		Timeout: time.Second,
		Transport: &http.Transport{
			TLSClientConfig: tlsCfg,
			// every host NAME goes to the fake web server; literal IPs are dialled as given
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, _ := net.SplitHostPort(addr)
				if net.ParseIP(host) == nil {
					addr = net.JoinHostPort("127.0.0.1", fmt.Sprint(f.web))
				} else {
					addr = net.JoinHostPort(host, port)
				}
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse },
	}
	return r
}

func TestDiscoverViaSRVFindsMailSmtpAndCalendarWithoutLogin(t *testing.T) {
	f := newFixture(t)
	r := f.resolver(map[string]*net.SRV{"imaps": {Target: "127.0.0.1.", Port: uint16(f.imap), Priority: 0, Weight: 5}})
	got, err := r.Discover(context.Background(), "Store@Example.Test")
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != "srv" || got.IMAPHost != "127.0.0.1" || got.IMAPPort != f.imap || !got.IMAPVerified {
		t.Fatalf("imap: %+v", got)
	}
	if !got.SMTPVerified || got.SMTPHost != "127.0.0.1" || got.SMTPPort != f.smtp {
		t.Fatalf("with no SMTP record the same host is tried and verified: %+v", got)
	}
	if !got.DAVVerified || got.DAVURL != fmt.Sprintf("https://127.0.0.1:%d/radicale/", f.web) {
		t.Fatalf("calendar server: %+v", got)
	}
	if !f.davHit {
		t.Fatal("the calendar server must have been asked")
	}
}

func TestSPAReturningHTMLForEveryPathIsNotACalendarServerNorAutoconfig(t *testing.T) {
	f := newFixture(t)
	f.acBody = "<!doctype html><title>Welcome to Modoboa</title>" // 200 + HTML, like a catch-all web app
	r := f.resolver(map[string]*net.SRV{"imaps": {Target: "127.0.0.1.", Port: uint16(f.imap)}})
	got, err := r.Discover(context.Background(), "me@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != "srv" {
		t.Fatalf("an HTML page is not an autoconfig document, source=%q", got.Source)
	}
	r2 := f.resolver(map[string]*net.SRV{"imaps": {Target: "127.0.0.1.", Port: uint16(f.imap)}})
	r2.DAVPort = f.web
	if r2.hasDAV(context.Background(), fmt.Sprintf("https://127.0.0.1:%d/anything/", f.web)) {
		t.Fatal("a page without the DAV header must not count as a calendar server")
	}
}

func TestAutoconfigXMLIsUsedWithPlaceholders(t *testing.T) {
	f := newFixture(t)
	f.acBody = fmt.Sprintf(`<?xml version="1.0"?><clientConfig version="1.1"><emailProvider id="x">
		<incomingServer type="imap"><hostname>127.0.0.1</hostname><port>%d</port><socketType>SSL</socketType><username>%%EMAILADDRESS%%</username></incomingServer>
		<incomingServer type="pop3"><hostname>pop.example.test</hostname><port>995</port><socketType>SSL</socketType></incomingServer>
		<outgoingServer type="smtp"><hostname>127.0.0.1</hostname><port>%d</port><socketType>SSL</socketType></outgoingServer>
		</emailProvider></clientConfig>`, f.imap, f.smtp)
	r := f.resolver(nil)
	got, err := r.Discover(context.Background(), "me@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != "autoconfig" || got.IMAPPort != f.imap || got.SMTPPort != f.smtp || !got.IMAPVerified || !got.SMTPVerified {
		t.Fatalf("autoconfig: %+v", got)
	}
}

func TestAutoconfigOffering_OnlyStartTLSIsNotUsed(t *testing.T) {
	f := newFixture(t)
	f.acBody = `<clientConfig><emailProvider id="x"><incomingServer type="imap"><hostname>127.0.0.1</hostname><port>143</port><socketType>STARTTLS</socketType></incomingServer></emailProvider></clientConfig>`
	r := f.resolver(map[string]*net.SRV{"imaps": {Target: "127.0.0.1.", Port: uint16(f.imap)}})
	got, err := r.Discover(context.Background(), "me@example.test")
	if err != nil || got.Source != "srv" || got.IMAPPort != f.imap {
		t.Fatalf("lumanet only speaks implicit TLS, so STARTTLS-only entries are skipped: %+v %v", got, err)
	}
}

func TestPolicyFileWinsAndIsStillVerified(t *testing.T) {
	f := newFixture(t)
	file := filepath.Join(t.TempDir(), "domains.json")
	os.WriteFile(file, []byte(fmt.Sprintf(`{"EXAMPLE.test": {"imap": "127.0.0.1:%d", "smtp": "127.0.0.1:%d", "dav": "https://127.0.0.1:%d/radicale/"}}`, f.imap, f.smtp, f.web)), 0o600)
	r := f.resolver(nil, file)
	got, err := r.Discover(context.Background(), "me@example.test")
	if err != nil || got.Source != "policy" || !got.IMAPVerified || !got.SMTPVerified || !got.DAVVerified {
		t.Fatalf("policy: %+v %v", got, err)
	}

	// a policy pointing at a dead server is reported, not trusted blindly
	os.WriteFile(file, []byte(`{"example.test": {"imap": "127.0.0.1:1"}}`), 0o600)
	if _, err := f.resolver(nil, file).Discover(context.Background(), "me@example.test"); err == nil {
		t.Fatal("an unreachable policy server must not be reported as found")
	}
}

func TestPortThatIsNotIMAPIsNotAccepted(t *testing.T) {
	f := newFixture(t)
	web := f.banner(t, "HTTP/1.1 400 Bad Request\r\n")
	r := f.resolver(map[string]*net.SRV{"imaps": {Target: "127.0.0.1.", Port: uint16(web)}})
	r.IMAPPort = 1 // the common-name guesses cannot succeed either
	r.LookupMX = func(string) ([]*net.MX, error) { return nil, errors.New("none") }
	_, err := r.Discover(context.Background(), "me@example.test")
	if err == nil || !strings.Contains(err.Error(), "No mail server was found") {
		t.Fatalf("want a helpful error, got %v", err)
	}
}

func TestNoServerGivesAHelpfulMessage(t *testing.T) {
	f := newFixture(t)
	r := f.resolver(nil)
	r.IMAPPort = 1
	_, err := r.Discover(context.Background(), "me@nowhere.test")
	if err == nil || !strings.Contains(err.Error(), "Ask your administrator") {
		t.Fatalf("got %v", err)
	}
}

func TestBadEmailAddresses(t *testing.T) {
	r := (&fixture{}).resolver(nil)
	for _, bad := range []string{"", "nope", "a@", "@b.c", "a@localhost", "a@b c.d", "a@-b.c/x"} {
		if _, err := r.Discover(context.Background(), bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}
