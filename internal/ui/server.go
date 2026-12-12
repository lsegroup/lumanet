// SPDX-License-Identifier: Apache-2.0

// Package ui serves the lumanet web interface on the loopback interface. Every
// request must carry the per-start token (cookie) and the exact Host, and
// state-changing requests a custom header, so other local users, other
// websites and DNS-rebinding pages cannot talk to it.
package ui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"lse.group/lumanet/branding"
	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/contacts/thunderbird"
	"lse.group/lumanet/internal/discover"
)

//go:embed web
var webRoot embed.FS

const cookieName = "lumanet_token"

type Server struct {
	ws      *app.Workspace
	demo    bool
	session string // value of the session cookie

	lastPing atomic.Int64 // unix seconds of the last heartbeat from a window

	loginMu   sync.Mutex
	login     string // one-time token in the printed link
	loginUsed bool

	host string // exact Host header value we accept, set by Serve
	port string
	quit chan struct{}
	once sync.Once

	// Focus brings the main window to the front (set by the command when it has a native window).
	Focus func()

	// downloadDir and openFile are replaced by tests.
	downloadDir func() string
	openFile    func(path string) error

	// discover finds servers from an email address; tests replace it.
	discover func(ctx context.Context, email string) (discover.Result, error)

	// thunderbirdSources lists Thunderbird address books; tests replace it.
	thunderbirdSources func() []thunderbird.Source
	importMu           sync.Mutex
	davMu              sync.Mutex // one write to the calendar or address book at a time

	sendMu   sync.Mutex
	rejectMu sync.Mutex
	rejected map[[32]byte]bool // fingerprints of logins a server already refused

	jobMu  sync.Mutex
	job    string // name of the running job, empty when idle
	jobLog []string
}

func New(ws *app.Workspace, demo bool) *Server {
	return &Server{ws: ws, demo: demo, session: randomToken(), login: randomToken(), quit: make(chan struct{})}
}

func randomToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Done is closed when the server is asked to stop.
func (s *Server) Done() <-chan struct{} { return s.quit }

// Quit stops Serve.
func (s *Server) Quit() { s.once.Do(func() { close(s.quit) }) }

// Listen opens a loopback listener; port 0 picks a free one.
func Listen(port int) (net.Listener, error) {
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", itoa(port)))
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// URL is the address to open in the browser. The link works exactly once: it
// exchanges the login token for a session cookie, so a copy that other local
// users might read from the process list is useless afterwards.
func (s *Server) URL(ln net.Listener) string {
	return "http://" + ln.Addr().String() + "/?t=" + s.login
}

// NewURL makes a fresh one-time link (for a second window of the running program).
func (s *Server) NewURL(ln net.Listener) string {
	s.loginMu.Lock()
	s.login, s.loginUsed = randomToken(), false
	t := s.login
	s.loginMu.Unlock()
	return "http://" + ln.Addr().String() + "/?t=" + t
}

func (s *Server) redeemLogin(v string) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if s.loginUsed || subtle.ConstantTimeCompare([]byte(v), []byte(s.login)) != 1 {
		return false
	}
	s.loginUsed = true
	return true
}

// Serve blocks until the listener fails or POST /api/quit is called.
func (s *Server) Serve(ln net.Listener) error {
	s.host = ln.Addr().String()
	_, s.port, _ = net.SplitHostPort(s.host)
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case <-s.quit:
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func (s *Server) Handler() http.Handler {
	if s.host == "" {
		s.host = "127.0.0.1:0"
		s.port = "0"
	}
	mux := http.NewServeMux()
	web, _ := fs.Sub(webRoot, "web")
	mux.Handle("GET /", http.FileServerFS(web))
	logos := http.StripPrefix("/brand/", http.FileServerFS(branding.FS))
	mux.HandleFunc("GET /brand/{file}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		logos.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /theme.css", s.handleThemeCSS)
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		s.lastPing.Store(time.Now().Unix())
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/state", s.handleState)
	mux.HandleFunc("GET /api/messages", s.handleMessages)
	mux.HandleFunc("GET /api/messages/{id}", s.handleMessage)
	mux.HandleFunc("GET /api/messages/{id}/frame", s.handleFrame)
	mux.HandleFunc("GET /api/calendar", s.handleCalendar)
	mux.HandleFunc("GET /api/messages/{id}/reply", s.handleReply)
	mux.HandleFunc("GET /api/messages/{id}/attachments/{n}", s.handleAttachment)
	mux.HandleFunc("POST /api/messages/{id}/attachments/{n}/save", s.handleAttachmentSave)
	mux.HandleFunc("POST /api/messages/{id}/attachments/{n}/open", s.handleAttachmentOpen)
	mux.HandleFunc("POST /api/window/focus", s.handleFocus)
	mux.HandleFunc("POST /api/send", s.handleSend)
	mux.HandleFunc("POST /api/draft", s.handleDraft)
	mux.HandleFunc("POST /api/messages/{id}/redirect", s.handleRedirect)
	mux.HandleFunc("POST /api/messages/{id}/invite", s.handleInvite)
	mux.HandleFunc("POST /api/messages/bulk", s.handleBulk)
	mux.HandleFunc("POST /api/folders/empty", s.handleEmptyFolder)
	mux.HandleFunc("POST /api/prefs", s.handlePref)
	mux.HandleFunc("POST /api/messages/{id}/flags", s.handleFlags)
	mux.HandleFunc("POST /api/messages/{id}/move", s.handleMove)
	mux.HandleFunc("POST /api/calendar/events", s.handleEvent)
	mux.HandleFunc("POST /api/calendar/events/delete", s.handleEventDelete)
	mux.HandleFunc("POST /api/contacts/save", s.handleContactSave)
	mux.HandleFunc("POST /api/contacts/{id}/delete", s.handleContactDelete)
	mux.HandleFunc("GET /api/contacts/sources", s.handleContactSources)
	mux.HandleFunc("POST /api/contacts/import", s.handleContactImport)
	mux.HandleFunc("GET /api/contacts", s.handleContacts)
	mux.HandleFunc("GET /api/contacts/{id}", s.handleContact)
	mux.HandleFunc("GET /api/addresses", s.handleAddresses)
	mux.HandleFunc("GET /api/job", s.handleJob)
	mux.HandleFunc("POST /api/sync", s.handleSync)
	mux.HandleFunc("POST /api/reindex", s.handleReindex)
	mux.HandleFunc("POST /api/accounts/signatures", s.handleSignatures)
	mux.HandleFunc("POST /api/accounts/discover", s.handleDiscover)
	mux.HandleFunc("POST /api/accounts/test", s.handleAccountTest)
	mux.HandleFunc("POST /api/accounts", s.handleAccountSave)
	mux.HandleFunc("POST /api/accounts/{name}/remove", s.handleAccountRemove)
	mux.HandleFunc("POST /api/theme", s.handleTheme)
	mux.HandleFunc("POST /api/quit", s.handleQuit)
	return s.guard(mux)
}

func (s *Server) hostOK(h string) bool {
	return h == s.host || h == "localhost:"+s.port
}

func (s *Server) sessionOK(v string) bool {
	return subtle.ConstantTimeCompare([]byte(v), []byte(s.session)) == 1
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cache-Control", "no-store")

		if !s.hostOK(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if t := r.URL.Query().Get("t"); t != "" && r.Method == http.MethodGet && s.redeemLogin(t) {
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, r.URL.Path, http.StatusSeeOther)
			return
		}
		c, err := r.Cookie(cookieName)
		if err != nil || !s.sessionOK(c.Value) {
			http.Error(w, "Not signed in. Open the address printed by `lumanet ui`.", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-Requested-With") != "lumanet" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if o := r.Header.Get("Origin"); o != "" {
				if u, err := url.Parse(o); err != nil || !s.hostOK(u.Host) {
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// QuitWhenWindowsGone stops the server when no window has sent a heartbeat for
// timeout. It only starts counting after the first heartbeat.
func (s *Server) QuitWhenWindowsGone(timeout time.Duration) {
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-s.quit:
				return
			case <-t.C:
				if last := s.lastPing.Load(); last != 0 && time.Since(time.Unix(last, 0)) > timeout {
					s.Quit()
					return
				}
			}
		}
	}()
}

// handleFocus raises the main window: a reader window asks for it when it hands a reply over.
func (s *Server) handleFocus(w http.ResponseWriter, r *http.Request) {
	if s.Focus != nil {
		s.Focus()
	}
	w.WriteHeader(http.StatusNoContent)
}
