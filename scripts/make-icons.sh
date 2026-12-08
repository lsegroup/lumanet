#!/usr/bin/env bash
# Builds every PNG size of the LSE Group logo from branding/lse-logo-source.webp
# (1024x1024, transparent). Needs ImageMagick.
#
#   scripts/make-icons.sh
#
# 16-32 px fill the square for legibility; larger sizes keep a small margin.
set -euo pipefail
cd "$(dirname "$0")/../branding"
SRC=lse-logo-source.webp
SIZES="16 24 32 48 64 96 128 192 256 512"
TMP=$(mktemp -d); trap 'rm -rf "$TMP"' EXIT

magick "$SRC" -alpha set -fuzz 1% -trim +repage -background none -gravity center \
  -extent "%[fx:max(w,h)]x%[fx:max(w,h)]" "$TMP/base.png"

for s in $SIZES; do
  inner=$s
  [ "$s" -ge 48 ] && inner=$(( s * 92 / 100 ))
  sharpen=()
  [ "$s" -le 48 ] && sharpen=(-unsharp 0x0.5+0.6+0.02)
  magick "$TMP/base.png" -filter Lanczos -resize "${inner}x${inner}" "${sharpen[@]}" \
    -background none -gravity center -extent "${s}x${s}" -strip PNG32:"lse-logo-$s.png"
  echo "lse-logo-$s.png"
done
