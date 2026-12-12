# lumanet

Open-source enterprise workspace client for Linux, Windows and macOS: **email, calendar and address book** in one application, built on open standards. Written in Go, licensed under Apache-2.0.

Status: early (0.1.2). Mail, calendar and address book sync, plain-file storage, cross-account search, sending mail, account setup, themes and a web interface work. Installers for Windows (x64) and Linux (.deb) are on the [releases page](https://github.com/lsegroup/lumanet/releases); the Windows installer has not been tested by its authors on a real Windows machine yet.

## Native window

`lumanet ui` opens lumanet in its own window. On Linux you can build it with its own native
window (GTK + WebKitGTK, no browser involved): `scripts/build-native-linux.sh`. That build links
the system WebKitGTK (`libwebkit2gtk-4.1-0`); the script fetches the development files without
root if they are missing. The plain `go build` is pure Go and opens the window with an installed
Edge, Chrome, Chromium or Brave in app mode (`--tab` uses a normal tab). Links in mail open in
your default browser, downloads go to your Downloads folder.

## Try it

```
lumanet ui --demo      # fictional demo data in a temporary folder, nothing touches your accounts
lumanet ui             # your own accounts
```

This starts a local server on `127.0.0.1` and opens your browser. The link it prints works once; the server only answers on loopback, to your browser session. You can add accounts, write rich-text messages (fonts, colors, lists, tables, pictures, HTML signatures, attachments), reply and forward with the original quoted, redirect, star, mark spam, archive, delete, move and copy to any folder, and empty the Trash. Messages open in a window of their own (double click), remote images stay blocked until you show them or trust a sender or domain, and calendar invitations in mail can be accepted, answered tentatively or declined, with the event saved in the calendar you choose. The calendar has Day, Week, Month and Agenda views and follows the time zone and office hours of your profile. Changes are applied on screen at once and sent to the server at the next sync. The interface has a Thunderbird-style layout (folders, message list, reading pane), a menu bar, and three modules: Mail, Calendar and Address book. The search box searches all accounts at once and understands `domain:example.com`, `from:`, `to:`, `subject:"..."`, `folder:` and `account:`.

## Standards

| Area | Protocol / format |
|---|---|
| Mail | IMAP4rev1 over TLS, storage as Unix **mbox** (mboxrd) |
| Calendar | CalDAV, iCalendar (`.ics`), RFC 6578 sync, recurrence rules |
| Address book | CardDAV, vCard (`.vcf`) |
| Search index | SQLite (FTS5), a disposable cache |

## Your data

Everything lives in your own home folder, one tree per OS user:

```
~/.lumanet/
  config.json            accounts (no passwords) and settings
  index.db               search cache: delete it, `lumanet reindex` rebuilds it
  themes/ plugins/       your plugins
  <account>/
    email/               one mbox file per folder (INBOX.mbox, Work/Invoices.mbox, ...)
    addressbook/<book>/  one .vcf per contact
    calendar/<name>/     one .ics per event
```

The mbox, `.ics` and `.vcf` files are the source of truth and stay readable by any other tool. Passwords are kept in the OS keyring (Secret Service, Keychain, Credential Manager), never in files.

## Plugins and themes

A plugin is a folder with a `plugin.json`, built in or placed in `~/.lumanet/plugins/<id>/`. The first plugin type is `theme`: plain JSON with a fixed set of color roles, so every platform renders the same. No plugin code is executed.

```
lumanet theme list | show [ID] | css [ID] | set ID | validate PATH
```

## Build

```
go build ./cmd/lumanet            # Go 1.27+, no cgo needed
GOOS=windows go build ./cmd/lumanet
GOOS=darwin  go build ./cmd/lumanet
go test ./...
```

Browser smoke test of the interface (Node 22+ and Chromium): start `lumanet ui --demo --no-browser`, then `node scripts/ui-smoke.mjs '<printed link>' <screenshot-dir>`.

`LUMANET_RADICALE_LIB=<dir with radicale installed> go test ./...` additionally runs the CalDAV/CardDAV tests against a real Radicale server.

## Safety

Servers that forward logins to LDAP lock accounts after repeated failures. lumanet makes at most one login attempt per account and run, then blocks the account until you run `lumanet account unblock NAME`.

## License

Apache License 2.0, see `LICENSE` and `NOTICE`.
