#!/usr/bin/env bash
# Packages a built Linux dashboard binary as a Debian/Ubuntu .deb, so it shows
# up in the app menu with an icon instead of being a bare terminal binary.
#
#   scripts/linux-deb.sh <binary> <arch amd64|arm64> <version> <out-dir>
#
# Writes <out-dir>/ai-sessions-dashboard_<version>_<arch>.deb with:
#   /usr/bin/ai-sessions-dashboard        the dashboard binary
#   /usr/bin/ai-sessions-dashboard-open   launcher used by the menu entry
#   /usr/share/applications/ai-sessions-dashboard.desktop
#   /usr/share/icons/hicolor/scalable/apps/ai-sessions-dashboard.svg
#   /usr/share/icons/hicolor/256x256/apps/ai-sessions-dashboard.png (if rsvg-convert is installed)
#
# The launcher behaves like the macOS app: if the dashboard is already running
# it just reopens its page in the browser (xdg-open), otherwise it starts the
# server in the background (the server opens the browser itself) with output
# in ~/.local/state/ai-sessions-dashboard/log. Needs dpkg-deb.
set -euo pipefail

usage="usage: linux-deb.sh <binary> <arch amd64|arm64> <version> <out-dir>"
bin=${1:?$usage}
arch=${2:?$usage}
version=${3:?$usage}
out=${4:?$usage}
case $arch in amd64|arm64) ;; *) echo "$usage" >&2; exit 2 ;; esac
case $version in [0-9]*) ;; *) echo "version must start with a digit: $version" >&2; exit 2 ;; esac

pkg=ai-sessions-dashboard
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
root="$tmp/root"

install -d "$root/usr/bin" "$root/usr/share/icons/hicolor/scalable/apps"
install -m755 "$bin" "$root/usr/bin/$pkg"

cat > "$root/usr/bin/$pkg-open" <<'EOF'
#!/bin/sh
# Opens AI Sessions Dashboard: reopens the page if the server is already
# running for this user, otherwise starts it in the background.
bin=/usr/bin/ai-sessions-dashboard
state="${XDG_STATE_HOME:-$HOME/.local/state}/ai-sessions-dashboard"
log="$state/log"
if pgrep -u "$(id -u)" -f "^$bin( |\$)" >/dev/null 2>&1; then
  url=$(grep -o 'http://localhost:[0-9]*' "$log" 2>/dev/null | tail -n 1)
  exec xdg-open "${url:-http://localhost:8787}"
fi
mkdir -p "$state"
nohup "$bin" "$@" >>"$log" 2>&1 </dev/null &
EOF
chmod 755 "$root/usr/bin/$pkg-open"

install -d "$root/usr/share/applications"
cat > "$root/usr/share/applications/$pkg.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=AI Sessions Dashboard
GenericName=AI Token Usage Dashboard
Comment=Token usage of AI coding sessions (Claude Code, Codex, Copilot, opencode)
Exec=/usr/bin/$pkg-open
Icon=$pkg
Terminal=false
Categories=Development;
Keywords=AI;tokens;Claude;Codex;Copilot;usage;
StartupNotify=false
EOF
chmod 644 "$root/usr/share/applications/$pkg.desktop"

install -m644 "$here/AppIcon.svg" "$root/usr/share/icons/hicolor/scalable/apps/$pkg.svg"
if command -v rsvg-convert >/dev/null; then
  install -d "$root/usr/share/icons/hicolor/256x256/apps"
  rsvg-convert -w 256 -h 256 "$here/AppIcon.svg" -o "$root/usr/share/icons/hicolor/256x256/apps/$pkg.png"
  chmod 644 "$root/usr/share/icons/hicolor/256x256/apps/$pkg.png"
else
  echo "rsvg-convert not found: packaging the SVG icon only" >&2
fi

size=$(du -sk "$root/usr" | cut -f1)
install -d "$root/DEBIAN"
cat > "$root/DEBIAN/control" <<EOF
Package: $pkg
Version: $version
Architecture: $arch
Maintainer: Artur Faizov
Installed-Size: $size
Depends: xdg-utils
Section: devel
Priority: optional
Homepage: https://github.com/artur-faizov/AI-sessions-dashboard
Description: Local dashboard of AI coding session token usage
 AI Sessions Dashboard reads the local session logs of AI coding agents
 (Claude Code, Codex, Copilot, opencode) and shows token usage in a web page
 served on http://localhost:8787. The app-menu entry starts it in the
 background, or reopens the page in the browser if it is already running.
EOF

mkdir -p "$out"
deb="$out/${pkg}_${version}_${arch}.deb"
dpkg-deb --root-owner-group --build "$root" "$deb"
echo "Built $deb"
