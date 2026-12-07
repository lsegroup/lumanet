#!/usr/bin/env bash
# Builds lumanet with its own native window (GTK + WebKitGTK) on Linux.
#
# The default `go build` stays pure Go. The native window needs the WebKitGTK development
# files. If they are not installed (apt install libwebkit2gtk-4.1-dev), this script downloads
# the packages WITHOUT root and unpacks them into ~/.cache/lumanet-sysroot.
#
#   scripts/build-native-linux.sh [output-file]
set -euo pipefail
OUT=${1:-dist/lumanet-native}
cd "$(dirname "$0")/.."

if ! pkg-config --exists webkit2gtk-4.1 2>/dev/null; then
  SR=${LUMANET_SYSROOT:-$HOME/.cache/lumanet-sysroot}
  PC=$SR/usr/lib/x86_64-linux-gnu/pkgconfig
  if [ ! -f "$PC/webkit2gtk-4.1.pc" ]; then
    echo "unpacking the WebKitGTK development files into $SR (no root needed)"
    mkdir -p "$SR/debs"; (cd "$SR/debs" && apt-get download \
      comerr-dev libgssrpc4t64 libkadm5clnt-mit12 libkdb5-10t64 libkadm5srv-mit12 krb5-multidev \
      libjavascriptcoregtk-4.1-dev libnghttp2-dev libpsl-dev libkrb5-dev libsqlite3-dev libsoup-3.0-dev libwebkit2gtk-4.1-dev)
    for d in "$SR"/debs/*.deb; do dpkg -x "$d" "$SR"; done
    sed -i "s#^prefix=/usr#prefix=$SR/usr#; s#^libdir=/usr#libdir=$SR/usr#; s#^includedir=/usr#includedir=$SR/usr#; s#^exec_prefix=/usr#exec_prefix=$SR/usr#" "$PC"/*.pc
    for f in "$SR"/usr/lib/x86_64-linux-gnu/*.so; do
      t=$(readlink "$f" || true)
      [ -n "$t" ] && [ ! -e "$f" ] && ln -sf "/usr/lib/x86_64-linux-gnu/$(basename "$t")" "$f"
    done
  fi
  export PKG_CONFIG_PATH=$PC:$SR/usr/share/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}
fi

VERSION_FLAG=""
[ -n "${LUMANET_VERSION:-}" ] && VERSION_FLAG="-X lse.group/lumanet/internal/version.Version=$LUMANET_VERSION"
CGO_ENABLED=1 go build -tags native -trimpath -ldflags "-s -w $VERSION_FLAG" -o "$OUT" ./cmd/lumanet
echo "built $OUT (needs libwebkit2gtk-4.1-0 and GTK 3 at run time)"
