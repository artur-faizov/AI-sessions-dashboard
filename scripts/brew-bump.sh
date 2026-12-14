#!/usr/bin/env bash
# Points the Homebrew formula and cask (Formula/, Casks/) at a release: sets
# the version and the sha256 of each downloaded file.
#
#   scripts/brew-bump.sh <tag>
set -euo pipefail

tag=${1:?usage: brew-bump.sh <tag>}
ver=${tag#v}
base=https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/$tag
# a failed download must stop the bump, not commit the hash of nothing
sha() {
  local s
  s=$(curl -fsSL "$base/$1" | shasum -a 256 | cut -d' ' -f1)
  [[ $s =~ ^[0-9a-f]{64}$ && $s != e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 ]] ||
    { echo "brew-bump: bad download of $1" >&2; exit 1; }
  echo "$s"
}
# sed -i differs between GNU and BSD: write through a temp file
edit() { sed "$2" "$1" > "$1.tmp" && mv "$1.tmp" "$1"; }

f=Formula/ai-sessions-dashboard.rb
edit "$f" "s/^  version \".*\"/  version \"$ver\"/; s|/download/v[^/]*/|/download/$tag/|"
for a in dashboard-mac-darwin dashboard-lin-x64 dashboard-lin-arm64; do
  h=$(sha "$a")
  # the sha256 line right after this file's url
  edit "$f" "/\/$a\"/{n;s/sha256 \".*\"/sha256 \"$h\"/;}"
done

c=Casks/ai-sessions-dashboard.rb
h=$(sha ai-sessions-dashboard-mac.zip)
edit "$c" "s/^  version \".*\"/  version \"$ver\"/; s/^  sha256 \".*\"/  sha256 \"$h\"/"
echo "Homebrew formula and cask → $ver"
