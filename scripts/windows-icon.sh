#!/usr/bin/env bash
# Regenerates scripts/AppIcon.ico (16..256 px, used by the Windows installer and
# the shortcuts) and cmd/dashboard/rsrc_windows_amd64.syso from scripts/AppIcon.svg.
# macOS only: renders the svg with Quick Look.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
qlmanage -t -s 1024 -o "$tmp" scripts/AppIcon.svg >/dev/null
# trim most of the macOS-style transparent margin: Windows icons fill their square
sips --cropToHeightWidth 880 880 "$tmp/AppIcon.svg.png" --out "$tmp/icon.png" >/dev/null
go run scripts/make-ico.go "$tmp/icon.png" scripts/AppIcon.ico
# icon + version strings linked into dashboard.exe (the _windows_amd64 suffix
# keeps the .syso out of every other build)
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --manifest cli \
  --icon scripts/AppIcon.ico --product-name "AI Sessions Dashboard" \
  --file-description "AI Sessions Dashboard" --original-filename dashboard.exe \
  --out cmd/dashboard/rsrc
echo "Wrote scripts/AppIcon.ico and cmd/dashboard/rsrc_windows_amd64.syso"
