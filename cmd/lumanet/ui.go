// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"

	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/demo"
	"lse.group/lumanet/internal/ui"
	"lse.group/lumanet/internal/version"
)

func cmdUI(args []string) error {
	fs := flag.NewFlagSet("ui", flag.ExitOnError)
	demoMode := fs.Bool("demo", false, "use fictional demo data in a temporary folder instead of your accounts")
	port := fs.Int("port", 0, "local port (default: a free one)")
	noBrowser := fs.Bool("no-browser", false, "only print the address")
	fs.Parse(args)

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
	link := srv.URL(ln)
	fmt.Printf("%s %s\n", version.Name, version.Version)
	fmt.Println("Open this link in your browser (it works once):")
	fmt.Println("  " + link)
	if !*noBrowser {
		openBrowser(link)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go func() { <-ctx.Done(); srv.Quit() }()
	return srv.Serve(ln)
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
