#!/usr/bin/env bash
# Prints the top of a release's notes: the downloads grouped by kind, since
# GitHub lists release assets as one flat list (plus its own source archives).
#
#   scripts/release-notes.sh <tag>
set -euo pipefail

tag=${1:?usage: release-notes.sh <tag>}
ver=${tag#v}
d="https://github.com/artur-faizov/AI-sessions-dashboard/releases/download/$tag"
cat <<MD
## Downloads

**Installers** (recommended; the app can update itself)
| OS | File |
|---|---|
| 🍎 macOS (Apple Silicon) | [ai-sessions-dashboard-mac.zip]($d/ai-sessions-dashboard-mac.zip) · or Homebrew: \`brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard && brew trust artur-faizov/ai-sessions-dashboard && brew install --cask ai-sessions-dashboard\` |
| 🪟 Windows | [ai-sessions-dashboard-setup.exe]($d/ai-sessions-dashboard-setup.exe) |
| 🐧 Linux (Debian/Ubuntu) | [amd64 .deb]($d/ai-sessions-dashboard_amd64.deb) · [arm64 .deb]($d/ai-sessions-dashboard_arm64.deb) |

**JetBrains IDE plugin**
| File |
|---|
| [ai-sessions-dashboard-$ver.zip]($d/ai-sessions-dashboard-$ver.zip) (*Settings → Plugins → Install from disk*) |

**Standalone binaries** (no install, run from a terminal)
| OS | File |
|---|---|
| macOS (Apple Silicon) | [dashboard-mac-darwin]($d/dashboard-mac-darwin) |
| Windows | [dashboard.exe]($d/dashboard.exe) |
| Linux x64 / arm64 | [dashboard-lin-x64]($d/dashboard-lin-x64) · [dashboard-lin-arm64]($d/dashboard-lin-arm64) |

**Source code**: the *Source code* archives at the end of *Assets* (added by GitHub).

MD
