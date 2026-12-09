#!/usr/bin/env bash
# Builds the Windows x64 installer: dist/lumanet-<version>-windows-x64-setup.exe
#
#   LUMANET_VERSION=0.1.0 scripts/build-windows-installer.sh
#
# Needs Go and NSIS (makensis). If makensis is missing, the Debian/Ubuntu package is unpacked
# into ~/.cache/lumanet-tools without root. The icon is made from branding/ by scripts/make-icons.sh
# (ImageMagick) when packaging/windows/lumanet.ico is missing.
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${LUMANET_VERSION:-$(sed -n 's/^var Version = "\(.*\)"/\1/p' internal/version/version.go)}"
mkdir -p dist

if [ ! -f packaging/windows/lumanet.ico ]; then
  (cd branding && magick lse-logo-16.png lse-logo-24.png lse-logo-32.png lse-logo-48.png lse-logo-64.png lse-logo-128.png lse-logo-256.png ../packaging/windows/lumanet.ico)
fi

CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -H=windowsgui -X lse.group/lumanet/internal/version.Version=$VERSION" \
  -o dist/lumanet-windows-amd64.exe ./cmd/lumanet

if ! command -v makensis >/dev/null; then
  T="$HOME/.cache/lumanet-tools"
  if [ ! -x "$T/root/usr/bin/makensis" ]; then
    mkdir -p "$T/debs" && (cd "$T/debs" && apt-get download nsis nsis-common) && for d in "$T"/debs/nsis*.deb; do dpkg -x "$d" "$T/root"; done
  fi
  export NSISDIR="$T/root/usr/share/nsis"
  PATH="$T/root/usr/bin:$PATH"
fi

(cd packaging/windows && makensis -V2 -DVERSION="$VERSION" lumanet.nsi)
sha256sum "dist/lumanet-$VERSION-windows-x64-setup.exe"
