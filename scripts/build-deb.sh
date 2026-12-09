#!/usr/bin/env bash
# Builds the Debian/Ubuntu package: dist/lumanet_<version>_amd64.deb
#
#   LUMANET_VERSION=0.1.0 scripts/build-deb.sh
#
# The package holds the native-window build (GTK + WebKitGTK, see scripts/build-native-linux.sh), the
# menu entry and the icons in every size. It needs Ubuntu 22.04 / Debian 12 or newer (glibc 2.34).
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${LUMANET_VERSION:-$(sed -n 's/^var Version = "\(.*\)"/\1/p' internal/version/version.go)}"
OUT="dist/lumanet_${VERSION}_amd64.deb"
mkdir -p dist
LUMANET_VERSION="$VERSION" scripts/build-native-linux.sh dist/lumanet-native >/dev/null

ROOT="$(mktemp -d)"; trap 'rm -rf "$ROOT"' EXIT
install -Dm755 dist/lumanet-native "$ROOT/usr/bin/lumanet"
install -Dm644 packaging/linux/lumanet.desktop "$ROOT/usr/share/applications/lumanet.desktop"
for s in 16 24 32 48 64 96 128 192 256 512; do
  install -Dm644 "branding/lse-logo-$s.png" "$ROOT/usr/share/icons/hicolor/${s}x${s}/apps/lumanet.png"
done
install -Dm644 LICENSE "$ROOT/usr/share/doc/lumanet/LICENSE"
install -Dm644 NOTICE "$ROOT/usr/share/doc/lumanet/NOTICE"
cat > "$ROOT/usr/share/doc/lumanet/copyright" <<COPY
Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/
Upstream-Name: lumanet
Source: https://github.com/lsegroup/lumanet

Files: *
Copyright: LSE Group Corporation
License: Apache-2.0
 The full license text is in /usr/share/doc/lumanet/LICENSE. The LSE Group logo
 is a trademark of LSE Group and is not covered by that license.
COPY

chmod 644 "$ROOT/usr/share/doc/lumanet/copyright"
mkdir -p "$ROOT/DEBIAN"
SIZE=$(du -sk "$ROOT/usr" | cut -f1)
cat > "$ROOT/DEBIAN/control" <<CTRL
Package: lumanet
Version: $VERSION
Section: mail
Priority: optional
Architecture: amd64
Installed-Size: $SIZE
Depends: libc6 (>= 2.34), libgtk-3-0t64 | libgtk-3-0, libwebkit2gtk-4.1-0, libgdk-pixbuf-2.0-0, libglib2.0-0t64 | libglib2.0-0
Maintainer: LSE Group Corporation <obecker@lumanet.info>
Homepage: https://lumanet.info
Description: workspace client for mail, calendar and address book
 lumanet keeps email (IMAP, stored as mbox), calendar (CalDAV) and address book
 (CardDAV) in plain files you own, in one window, with search across all accounts.
 Open source, Apache-2.0.
CTRL
cat > "$ROOT/DEBIAN/postinst" <<'POST'
#!/bin/sh
set -e
if [ "$1" = configure ]; then
  command -v gtk-update-icon-cache >/dev/null && gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
  command -v update-desktop-database >/dev/null && update-desktop-database -q /usr/share/applications || true
fi
POST
cp "$ROOT/DEBIAN/postinst" "$ROOT/DEBIAN/postrm"
chmod 755 "$ROOT/DEBIAN/postinst" "$ROOT/DEBIAN/postrm"
dpkg-deb --root-owner-group --build "$ROOT" "$OUT" >/dev/null
sha256sum "$OUT"
