// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"lse.group/lumanet/internal/app"
	"lse.group/lumanet/internal/calendar"
	"lse.group/lumanet/internal/config"
	"lse.group/lumanet/internal/contacts"
	"lse.group/lumanet/internal/discover"
	"lse.group/lumanet/internal/layout"
	mailstore "lse.group/lumanet/internal/mail/store"
	"lse.group/lumanet/internal/plugin"
	"lse.group/lumanet/internal/version"
)

const usage = `lumanet - LSE Group enterprise workspace client (mail, calendar, contacts)

  lumanet account add --name N --email E --host H [--port 993] [--user U] [--dav-url URL]
  lumanet account list
  lumanet account unblock NAME
  lumanet discover ADDRESS          (find the mail, outgoing and calendar servers; never logs in)
  lumanet sync [--account N] [--only mail,calendar,contacts]
  lumanet ui [--demo] [--port N] [--no-browser]
  lumanet version
  lumanet status
  lumanet reindex [--account N] [--only mail,calendar,contacts]

  lumanet theme list | show [ID] | css [ID] | set ID | validate PATH

  lumanet mail show ID
  lumanet mail search [--from X] [--from-domain D] [--to X] [--subject S] [--text Q]
                      [--account N] [--folder F] [--limit N]

  lumanet calendar agenda [--days 7] [--from YYYY-MM-DD] [--account N]
  lumanet calendar list
  lumanet calendar add [--account N] --calendar NAME --title T --start "YYYY-MM-DD HH:MM"
                       [--end "YYYY-MM-DD HH:MM" | --duration 1h] [--location L] [--all-day]

  lumanet contacts search [--account N] [--book B] WORDS...
  lumanet contacts add [--account N] --book B --name X [--org O] [--email E]... [--phone P]...
`

var nameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	args := os.Args[2:]
	var err error
	switch os.Args[1] {
	case "account":
		err = cmdAccount(args)
	case "sync":
		err = cmdSync(args)
	case "discover":
		err = cmdDiscover(args)
	case "ui":
		err = cmdUI(args)
	case "version", "--version", "-v":
		fmt.Println(version.Name, version.Version)
	case "status":
		err = cmdStatus()
	case "reindex":
		err = cmdReindex(args)
	case "theme":
		err = cmdTheme(args)
	case "mail":
		err = cmdMail(args)
	case "calendar":
		err = cmdCalendar(args)
	case "contacts":
		err = cmdContacts(args)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func readPassword(prompt string) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func consoleLog() func(string, ...any) {
	var mu sync.Mutex
	return func(format string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Printf(format+"\n", a...)
	}
}

// blockAccount records a rejected login so no further attempt is made until
// the user fixes the password.
func blockAccount(cfg *config.File, name string) {
	app.BlockAccount(cfg, name)
	fmt.Fprintf(os.Stderr, "%s: LOGIN REJECTED, account blocked to avoid a lockout. No further attempts until: lumanet account unblock %s\n", name, name)
}

// pickAccount resolves --account, defaulting to the only configured account
// that has a DAV URL.
func pickAccount(cfg *config.File, name string) (config.Account, error) {
	if name != "" {
		a := cfg.Find(name)
		if a == nil {
			return config.Account{}, fmt.Errorf("no such account %q", name)
		}
		return *a, nil
	}
	var cands []config.Account
	for _, a := range cfg.Accounts {
		if a.DAVURL != "" {
			cands = append(cands, a)
		}
	}
	if len(cands) != 1 {
		return config.Account{}, errors.New("--account is required (zero or several accounts have a dav_url)")
	}
	return cands[0], nil
}

func guardBlocked(a config.Account) error {
	if a.AuthBlocked {
		return fmt.Errorf("account %q is blocked after a failed login; run: lumanet account unblock %s", a.Name, a.Name)
	}
	return nil
}

func cmdAccount(args []string) error {
	if len(args) == 0 {
		return errors.New("account: expected add, list or unblock")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	switch args[0] {
	case "add":
		fs := flag.NewFlagSet("account add", flag.ExitOnError)
		name := fs.String("name", "", "short account name")
		email := fs.String("email", "", "email address")
		host := fs.String("host", "", "IMAP host")
		port := fs.Int("port", 993, "IMAP port (implicit TLS)")
		user := fs.String("user", "", "login name (default: email address)")
		davURL := fs.String("dav-url", "", "CalDAV/CardDAV root, e.g. https://mail.example.org/radicale/")
		fs.Parse(args[1:])
		if !nameRe.MatchString(*name) || *email == "" || *host == "" {
			return errors.New("--name (letters, digits, . _ -), --email and --host are required")
		}
		if *user == "" {
			*user = *email
		}
		pw, err := readPassword("Password for " + *email + ": ")
		if err != nil {
			return err
		}
		if err := config.SetPassword(*name, pw); err != nil {
			return fmt.Errorf("store password in keyring: %w (or set LUMANET_PASSWORD_<NAME>)", err)
		}
		cfg.Upsert(config.Account{Name: *name, Email: *email, Username: *user, Host: *host, Port: *port, DAVURL: *davURL})
		if err := cfg.Save(); err != nil {
			return err
		}
		fmt.Printf("account %q saved\n", *name)
	case "list":
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tEMAIL\tIMAP\tDAV\tSTATE")
		for _, a := range cfg.Accounts {
			state := "ok"
			if a.AuthBlocked {
				state = "BLOCKED (auth failed)"
			}
			dav := a.DAVURL
			if dav == "" {
				dav = "-"
			}
			fmt.Fprintf(w, "%s\t%s\t%s:%d\t%s\t%s\n", a.Name, a.Email, a.Host, a.Port, dav, state)
		}
		w.Flush()
	case "unblock":
		if len(args) != 2 {
			return errors.New("usage: account unblock NAME")
		}
		a := cfg.Find(args[1])
		if a == nil {
			return fmt.Errorf("no such account %q", args[1])
		}
		pw, err := readPassword("New password for " + a.Email + " (empty = keep stored): ")
		if err != nil {
			return err
		}
		if pw != "" {
			if err := config.SetPassword(a.Name, pw); err != nil {
				return err
			}
		}
		a.AuthBlocked = false
		if err := cfg.Save(); err != nil {
			return err
		}
		fmt.Printf("account %q unblocked\n", a.Name)
	default:
		return fmt.Errorf("account: unknown subcommand %q", args[0])
	}
	return nil
}

func cmdSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	only := fs.String("account", "", "sync only this account")
	what := fs.String("only", "mail,calendar,contacts", "comma-separated modules to sync")
	fs.Parse(args)

	w, err := parseWhat(*what)
	if err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ws, err := app.Open()
	if err != nil {
		return err
	}
	defer ws.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ws.SyncAccounts(ctx, cfg, *only, w, consoleLog())
	return nil
}

func cmdStatus() error {
	ws, err := app.Open()
	if err != nil {
		return err
	}
	defer ws.Close()
	mailStats, err := ws.Mail.Stats()
	if err != nil {
		return err
	}
	fmt.Println("MAIL")
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	for _, s := range mailStats {
		fmt.Fprintf(w, "  %s\t%d folders\t%d messages\n", s.Account, s.Folders, s.Messages)
	}
	w.Flush()
	cals, err := ws.Calendar.Collections("")
	if err != nil {
		return err
	}
	fmt.Println("CALENDARS")
	for _, c := range cals {
		fmt.Printf("  %s / %s\n", c.Account, c.Name)
	}
	books, err := ws.Contacts.Books("")
	if err != nil {
		return err
	}
	fmt.Println("ADDRESS BOOKS")
	for _, b := range books {
		fmt.Printf("  %s / %s\n", b.Account, b.Name)
	}
	return nil
}

const defaultTheme = "lumanet-light"

func cmdTheme(args []string) error {
	if len(args) == 0 {
		return errors.New("theme: expected list, show, css, set or validate")
	}
	if args[0] == "validate" {
		if len(args) != 2 {
			return errors.New("usage: theme validate PATH (a theme.json file or a plugin folder)")
		}
		return validateTheme(args[1])
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	l, err := layout.Default()
	if err != nil {
		return err
	}
	plugins, perrs := plugin.Discover(l.PluginsDir())
	themes, terrs := plugin.Themes(plugins)
	for _, e := range append(perrs, terrs...) {
		fmt.Fprintln(os.Stderr, "warning:", e)
	}
	active := cfg.Theme
	if active == "" {
		active = defaultTheme
	}
	pick := func() (*plugin.Theme, string, error) {
		id := active
		if len(args) > 1 {
			id = args[1]
		}
		t, ok := themes[id]
		if !ok {
			return nil, id, fmt.Errorf("no theme %q (see: lumanet theme list)", id)
		}
		return t, id, nil
	}
	switch args[0] {
	case "list":
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		for _, p := range plugins {
			if p.Type != plugin.TypeTheme {
				continue
			}
			mark, src := " ", "installed"
			if p.ID == active {
				mark = "*"
			}
			if p.Builtin {
				src = "built-in"
			}
			fmt.Fprintf(w, "%s %s\t%s\t%s\t%s\n", mark, p.ID, p.Name, p.Version, src)
		}
		return w.Flush()
	case "show":
		t, id, err := pick()
		if err != nil {
			return err
		}
		fmt.Printf("%s (%s, base %s)\n", id, t.Name, t.Base)
		for _, r := range plugin.Roles {
			fmt.Printf("  %-14s %s\n", r, t.Colors[r])
		}
		for _, w := range t.Warnings() {
			fmt.Println("  warning:", w)
		}
	case "css":
		t, _, err := pick()
		if err != nil {
			return err
		}
		fmt.Print(t.CSS())
	case "set":
		if len(args) != 2 {
			return errors.New("usage: theme set ID")
		}
		if _, ok := themes[args[1]]; !ok {
			return fmt.Errorf("no theme %q (see: lumanet theme list)", args[1])
		}
		cfg.Theme = args[1]
		if err := cfg.Save(); err != nil {
			return err
		}
		fmt.Println("theme set to", args[1])
	default:
		return fmt.Errorf("theme: unknown subcommand %q", args[0])
	}
	return nil
}

func validateTheme(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	var t *plugin.Theme
	if st.IsDir() {
		p, err := plugin.LoadDir(path)
		if err != nil {
			return err
		}
		if t, err = p.LoadTheme(); err != nil {
			return err
		}
		fmt.Printf("plugin %s %s: ok\n", p.ID, p.Version)
	} else {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if t, err = plugin.ParseTheme(f); err != nil {
			return err
		}
		fmt.Println("theme.json: ok")
	}
	for _, w := range t.Warnings() {
		fmt.Println("warning:", w)
	}
	return nil
}

func parseWhat(list string) (app.What, error) {
	var w app.What
	for _, m := range strings.Split(list, ",") {
		switch strings.TrimSpace(m) {
		case "mail":
			w.Mail = true
		case "calendar":
			w.Calendar = true
		case "contacts":
			w.Contacts = true
		default:
			return w, fmt.Errorf("unknown module %q", m)
		}
	}
	return w, nil
}

func cmdReindex(args []string) error {
	fs := flag.NewFlagSet("reindex", flag.ExitOnError)
	only := fs.String("account", "", "reindex only this account")
	what := fs.String("only", "mail,calendar,contacts", "comma-separated modules")
	fs.Parse(args)
	w, err := parseWhat(*what)
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ws, err := app.Open()
	if err != nil {
		return err
	}
	defer ws.Close()
	logf := consoleLog()
	for _, a := range cfg.Accounts {
		if *only != "" && a.Name != *only {
			continue
		}
		if err := ws.Reindex(a, w, logf); err != nil {
			return fmt.Errorf("%s: %w", a.Name, err)
		}
	}
	return nil
}

func cmdMail(args []string) error {
	if len(args) == 2 && args[0] == "show" {
		id, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return fmt.Errorf("bad message id %q", args[1])
		}
		ws, err := app.Open()
		if err != nil {
			return err
		}
		defer ws.Close()
		raw, err := ws.ReadMessage(id)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(raw)
		return err
	}
	if len(args) == 0 || args[0] != "search" {
		return errors.New("mail: expected search or show")
	}
	fs := flag.NewFlagSet("mail search", flag.ExitOnError)
	var q mailstore.Query
	fs.StringVar(&q.From, "from", "", "sender name or address contains")
	fs.StringVar(&q.FromDomain, "from-domain", "", "sender domain (includes subdomains), e.g. reddit.com")
	fs.StringVar(&q.To, "to", "", "recipient contains")
	fs.StringVar(&q.Subject, "subject", "", "subject contains")
	fs.StringVar(&q.Text, "text", "", "full-text over subject, sender, recipients")
	fs.StringVar(&q.Account, "account", "", "limit to one account")
	fs.StringVar(&q.Folder, "folder", "", "folder name contains")
	fs.IntVar(&q.Limit, "limit", 200, "max results")
	fs.Parse(args[1:])

	ws, err := app.Open()
	if err != nil {
		return err
	}
	defer ws.Close()
	msgs, err := ws.Mail.Search(q)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	for _, m := range msgs {
		from := m.FromAddr
		if m.FromName != "" {
			from = m.FromName + " <" + m.FromAddr + ">"
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n", m.ID, m.Date.Local().Format("2006-01-02 15:04"),
			m.Account, trunc(m.Folder, 24), trunc(from, 44), trunc(m.Subject, 70))
	}
	w.Flush()
	fmt.Fprintf(os.Stderr, "%d result(s)\n", len(msgs))
	return nil
}

func parseWhen(s string) (time.Time, bool, error) {
	s = strings.TrimSpace(s)
	if t, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local); err == nil {
		return t, false, nil
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("bad date %q (use YYYY-MM-DD or \"YYYY-MM-DD HH:MM\")", s)
	}
	return t, true, nil
}

func cmdCalendar(args []string) error {
	if len(args) == 0 {
		return errors.New("calendar: expected agenda, list or add")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ws, err := app.Open()
	if err != nil {
		return err
	}
	defer ws.Close()

	switch args[0] {
	case "list":
		cols, err := ws.Calendar.Collections("")
		if err != nil {
			return err
		}
		for _, c := range cols {
			fmt.Printf("%s\t%s\t%s\n", c.Account, c.Name, c.Href)
		}
	case "agenda":
		fs := flag.NewFlagSet("calendar agenda", flag.ExitOnError)
		days := fs.Int("days", 7, "number of days")
		from := fs.String("from", "", "start date (default today)")
		account := fs.String("account", "", "limit to one account")
		fs.Parse(args[1:])
		start := time.Now().In(time.Local)
		start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.Local)
		if *from != "" {
			t, _, err := parseWhen(*from)
			if err != nil {
				return err
			}
			start = t
		}
		end := start.AddDate(0, 0, *days)
		events, err := ws.Calendar.Candidates(*account, start, end)
		if err != nil {
			return err
		}
		occ, errs := calendar.Agenda(events, start, end)
		day := ""
		for _, o := range occ {
			if d := o.Start.Local().Format("Mon 2006-01-02"); d != day {
				day = d
				fmt.Println(day)
			}
			when := "all day    "
			if !o.AllDay {
				when = o.Start.Local().Format("15:04") + "-" + o.End.Local().Format("15:04") + " "
			}
			loc := ""
			if o.Location != "" {
				loc = "  @ " + o.Location
			}
			fmt.Printf("  %s%s%s  [%s]\n", when, o.Summary, loc, o.Account)
		}
		if len(errs) > 0 {
			fmt.Fprintf(os.Stderr, "%d event(s) could not be expanded\n", len(errs))
		}
	case "add":
		fs := flag.NewFlagSet("calendar add", flag.ExitOnError)
		account := fs.String("account", "", "account name")
		cal := fs.String("calendar", "", "calendar name")
		title := fs.String("title", "", "event title")
		startS := fs.String("start", "", "start")
		endS := fs.String("end", "", "end (default start + duration)")
		dur := fs.Duration("duration", time.Hour, "duration when --end is not given")
		location := fs.String("location", "", "location")
		allDay := fs.Bool("all-day", false, "all-day event")
		fs.Parse(args[1:])
		if *cal == "" || *title == "" || *startS == "" {
			return errors.New("--calendar, --title and --start are required")
		}
		acct, err := pickAccount(cfg, *account)
		if err != nil {
			return err
		}
		if err := guardBlocked(acct); err != nil {
			return err
		}
		start, dateOnly, err := parseWhen(*startS)
		if err != nil {
			return err
		}
		end := start.Add(*dur)
		if *allDay || dateOnly {
			*allDay = true
			end = start.AddDate(0, 0, 1)
		}
		if *endS != "" {
			if end, _, err = parseWhen(*endS); err != nil {
				return err
			}
		}
		hc, err := app.DAVHTTP(acct)
		if err != nil {
			return err
		}
		uid, err := calendar.Create(context.Background(), hc, acct.DAVURL, acct.Name, ws.Calendar,
			calendar.NewEvent{Calendar: *cal, Title: *title, Location: *location, Start: start, End: end, AllDay: *allDay}, consoleLog())
		if app.IsAuthError(err) {
			blockAccount(cfg, acct.Name)
		}
		if err != nil {
			return err
		}
		fmt.Println("created event", uid)
	default:
		return fmt.Errorf("calendar: unknown subcommand %q", args[0])
	}
	return nil
}

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func cmdContacts(args []string) error {
	if len(args) == 0 {
		return errors.New("contacts: expected search or add")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ws, err := app.Open()
	if err != nil {
		return err
	}
	defer ws.Close()

	switch args[0] {
	case "search":
		fs := flag.NewFlagSet("contacts search", flag.ExitOnError)
		account := fs.String("account", "", "limit to one account")
		book := fs.String("book", "", "address book href")
		limit := fs.Int("limit", 200, "max results")
		fs.Parse(args[1:])
		res, err := ws.Contacts.Search(contacts.Query{Account: *account, Book: *book, Text: strings.Join(fs.Args(), " "), Limit: *limit})
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		for _, c := range res {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", c.Account, trunc(c.Name, 32), trunc(c.Org, 24), trunc(c.Emails, 50), trunc(c.Phones, 30))
		}
		w.Flush()
		fmt.Fprintf(os.Stderr, "%d result(s)\n", len(res))
	case "add":
		fs := flag.NewFlagSet("contacts add", flag.ExitOnError)
		account := fs.String("account", "", "account name")
		book := fs.String("book", "", "address book name")
		name := fs.String("name", "", "full name")
		org := fs.String("org", "", "organisation")
		var emails, phones stringList
		fs.Var(&emails, "email", "email address (repeatable)")
		fs.Var(&phones, "phone", "phone number (repeatable)")
		fs.Parse(args[1:])
		if *book == "" || *name == "" {
			return errors.New("--book and --name are required")
		}
		acct, err := pickAccount(cfg, *account)
		if err != nil {
			return err
		}
		if err := guardBlocked(acct); err != nil {
			return err
		}
		hc, err := app.DAVHTTP(acct)
		if err != nil {
			return err
		}
		uid, err := contacts.Create(context.Background(), hc, acct.DAVURL, acct.Name, ws.Contacts,
			contacts.NewContact{Book: *book, Name: *name, Org: *org, Emails: emails, Phones: phones}, consoleLog())
		if app.IsAuthError(err) {
			blockAccount(cfg, acct.Name)
		}
		if err != nil {
			return err
		}
		fmt.Println("created contact", uid)
	default:
		return fmt.Errorf("contacts: unknown subcommand %q", args[0])
	}
	return nil
}

func trunc(s string, n int) string {
	r := []rune(strings.ReplaceAll(s, "\n", " "))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}

func cmdDiscover(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: lumanet discover ADDRESS")
	}
	home, err := config.Home()
	if err != nil {
		return err
	}
	res, err := discover.Default("/etc/lumanet/domains.json", filepath.Join(home, "domains.json")).Discover(context.Background(), args[0])
	for _, n := range res.Notes {
		fmt.Println(" ", n)
	}
	if err != nil {
		return err
	}
	yes := func(ok bool) string {
		if ok {
			return "verified"
		}
		return "not found"
	}
	fmt.Printf("found through: %s\n", res.Source)
	fmt.Printf("  mail (IMAP)      %s:%d  %s\n", res.IMAPHost, res.IMAPPort, yes(res.IMAPVerified))
	fmt.Printf("  outgoing (SMTP)  %s:%d  %s\n", res.SMTPHost, res.SMTPPort, yes(res.SMTPVerified))
	fmt.Printf("  calendar/contacts %s  %s\n", res.DAVURL, yes(res.DAVVerified))
	return nil
}
