// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"lse.group/lumanet/branding"
	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/appwindow"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/demo"
	"lse.group/lumanet/internal/nativewin"
	"lse.group/lumanet/internal/ui"
	"lse.group/lumanet/internal/version"
)

// instancePort is the loopback port that the running program holds, so that a second
// start knows the program is already running and asks it for another window.
const instancePort = "127.0.0.1:47821"

func cmdUI(args []string) error {
	fs := flag.NewFlagSet("ui", flag.ExitOnError)
	demoMode := fs.Bool("demo", false, "use fictional demo data in a temporary folder instead of your accounts")
	port := fs.Int("port", 0, "local port (default: a free one)")
	noBrowser := fs.Bool("no-browser", false, "only print the address; open no window")
	tab := fs.Bool("tab", false, "open in a normal browser tab instead of the application window")
	chromeWindow := fs.Bool("browser-window", false, "use a browser engine window even if this build has the native window")
	browser := fs.String("browser", "", "program to use for the application window (Edge, Chrome, Chromium or Brave)")
	fs.Parse(args)

	var lock net.Listener
	if !*demoMode && !*noBrowser {
		l, err := net.Listen("tcp", instancePort)
		if err != nil { // already running: ask it to open another window
			if c, derr := net.DialTimeout("tcp", instancePort, 2*time.Second); derr == nil {
				c.Close()
				fmt.Println("lumanet is already running; opening another window.")
				return nil
			}
			return fmt.Errorf("lumanet is already running or the port %s is in use", instancePort)
		}
		lock = l
	}

	if *demoMode {
		home, err := demo.Home()
		if err != nil {
			return err
		}
		defer os.RemoveAll(home)
		os.Setenv("LUMANET_HOME", home)
	}
	ws, err := app.Open()
	if err != nil {
		return err
	}
	defer ws.Close()
	if *demoMode {
		if err := demo.Seed(ws.Layout, ws); err != nil {
			return fmt.Errorf("seed demo data: %w", err)
		}
	}
	if cfg, err := config.Load(); err == nil && !*demoMode {
		go ws.BackfillAttachments(cfg.Accounts, func(f string, a ...any) { fmt.Printf(f+"\n", a...) })
	}

	srv := ui.New(ws, *demoMode)
	ln, err := ui.Listen(*port)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-ctx.Done(); srv.Quit() }()

	link := srv.URL(ln)
	fmt.Printf("%s %s\n", version.Name, version.Version)

	if nativewin.Available && !*noBrowser && !*tab && !*chromeWindow {
		return runNative(srv, ln, lock, link)
	}

	var windows []*appwindow.Window
	var wmu sync.Mutex
	open := func(link string) {
		if *noBrowser {
			return
		}
		if !*tab {
			exe, ferr := appwindow.Find(runtime.GOOS, *browser)
			if ferr == nil {
				home, _ := os.UserHomeDir()
				root, _ := config.Home()
				w, oerr := appwindow.Open(exe, link, appwindow.ProfileDir(exe, home, root))
				if oerr == nil {
					wmu.Lock()
					windows = append(windows, w)
					first := len(windows) == 1
					wmu.Unlock()
					if first {
						started := time.Now()
						go func() {
							w.Wait()
							if time.Since(started) > 8*time.Second {
								srv.Quit() // the user closed the window
								return
							}
							// The browser handed the window to an already running copy and exited at once,
							// so its exit says nothing: rely on the page's heartbeat instead.
							srv.QuitWhenWindowsGone(3 * time.Minute)
						}()
					}
					return
				}
				fmt.Println("Could not open the application window:", oerr)
			} else {
				fmt.Println(ferr.Error() + "; using your normal browser instead.")
			}
		}
		openBrowser(link)
	}
	if *noBrowser {
		fmt.Println("Open this link in your browser (it works once):")
		fmt.Println("  " + link)
	}
	open(link)

	if lock != nil {
		defer lock.Close()
		go func() {
			for {
				c, err := lock.Accept()
				if err != nil {
					return
				}
				c.Close()
				open(srv.NewURL(ln))
			}
		}()
	}

	err = srv.Serve(ln)
	wmu.Lock()
	for _, w := range windows {
		w.Close()
	}
	wmu.Unlock()
	return err
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err == nil {
		go cmd.Wait()
	}
}

// runNative shows the interface in lumanet's own native window. The window loop
// owns the main thread; the server runs beside it.
func runNative(srv *ui.Server, ln net.Listener, lock net.Listener, link string) error {
	if lock != nil {
		defer lock.Close()
		go func() {
			for {
				c, err := lock.Accept()
				if err != nil {
					return
				}
				c.Close()
				nativewin.Present()
			}
		}()
	}
	srv.Focus = nativewin.Present
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	go func() { <-srv.Done(); nativewin.Quit() }()

	err := nativewin.Run(nativewin.Options{
		URL: link, Title: version.Name, Icons: branding.WindowIcons(), Width: 1400, Height: 900,
		OpenExternal: openExternal,
		OnClosed:     srv.Quit,
	})
	srv.Quit()
	if serr := <-served; err == nil {
		err = serr
	}
	return err
}

// openExternal opens a link outside the application: web pages in the default
// browser, mail links in the composer.
func openExternal(link string) {
	u, err := url.Parse(link)
	if err != nil {
		return
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		openBrowser(link)
	case "mailto":
		addr := u.Opaque
		if addr == "" {
			addr = u.Path
		}
		q := u.Query()
		js := fmt.Sprintf("if (typeof openCompose === 'function') openCompose({to: %s, subject: %s, body: %s});",
			jsString(addr), jsString(q.Get("subject")), jsString(q.Get("body")))
		nativewin.EvalJS(js)
	}
}

func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
