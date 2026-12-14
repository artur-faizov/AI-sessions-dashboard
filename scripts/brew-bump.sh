#!/usr/bin/env bash
# Points the Homebrew formula and cask (Formula/, Casks/) at a release: sets
# the version and the sha256 of each downloaded file.
#
#   scripts/brew-bump.sh <tag>
set -euo pipefail

tag=${1:?usage: brew-bump.sh <tag>}
ver=${tag#v}
base=https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/$tag
sha() { curl -fsSL "$base/$1" | shasum -a 256 | cut -d' ' -f1; }
# sed -i differs between GNU and BSD: write through a temp file
edit() { sed "$2" "$1" > "$1.tmp" && mv "$1.tmp" "$1"; }

f=Formula/ai-sessions-dashboard.rb
edit "$f" "s/^  version \".*\"/  version \"$ver\"/; s|/download/v[^/]*/|/download/$tag/|"
for a in dashboard-mac-darwin dashboard-lin-x64 dashboard-lin-arm64; do
  # the sha256 line right after this file's url
  edit "$f" "/\/$a\"/{n;s/sha256 \".*\"/sha256 \"$(sha "$a")\"/;}"
done

c=Casks/ai-sessions-dashboard.rb
edit "$c" "s/^  version \".*\"/  version \"$ver\"/; s/^  sha256 \".*\"/  sha256 \"$(sha ai-sessions-dashboard-mac.zip)\"/"
echo "Homebrew formula and cask → $ver"
