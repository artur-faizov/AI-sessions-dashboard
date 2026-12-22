# AI Sessions Dashboard

[![Release](https://img.shields.io/github/v/release/artur-faizov/AI-sessions-dashboard)](https://github.com/artur-faizov/AI-sessions-dashboard/releases/latest)
[![JetBrains Plugin](https://img.shields.io/jetbrains/plugin/v/35961?label=JetBrains%20plugin)](https://plugins.jetbrains.com/plugin/35961-ai-sessions-dashboard)

See where your tokens go: a local, read-only dashboard of **Claude Code** and **Codex**
sessions (also OpenCode and GitHub Copilot CLI) with every subagent, its context size,
tokens spent and estimated cost.

![Sessions tree and the AI calls of the selected session](docs/screenshots/sessions-and-calls.png)

## Features

- **One tree for all agents** — sessions grouped by project, subagents nested to any depth
- **Per session** — model, duration, max context size, tokens spent, cost at prices you set
- **Per AI call** — context growth, cache hits and misses, the prompt or tool result that triggered it
- **Live alerts** — sound and a blinking row when an agent asks a question, waits for a
  permission or has finished
- **Private** — reads the agents' local session files read-only; nothing leaves your machine
  (the only request out is the optional update check to GitHub)

## Install

| OS | Download | Or |
| --- | --- | --- |
| 🍎 **macOS** (Apple Silicon) | [ai-sessions-dashboard-mac.zip](https://github.com/artur-faizov/AI-sessions-dashboard/releases/latest/download/ai-sessions-dashboard-mac.zip) | Homebrew, see below |
| 🐧 **Ubuntu / Debian** | [amd64 .deb](https://github.com/artur-faizov/AI-sessions-dashboard/releases/latest/download/ai-sessions-dashboard_amd64.deb) · [arm64 .deb](https://github.com/artur-faizov/AI-sessions-dashboard/releases/latest/download/ai-sessions-dashboard_arm64.deb) | |
| 🪟 **Windows** | [ai-sessions-dashboard-setup.exe](https://github.com/artur-faizov/AI-sessions-dashboard/releases/latest/download/ai-sessions-dashboard-setup.exe) | |
| 🧩 **JetBrains IDE** | [Marketplace plugin](https://plugins.jetbrains.com/plugin/35961-ai-sessions-dashboard) | |

<details>
<summary><b>🍎 macOS</b></summary>

**Download:** unzip [ai-sessions-dashboard-mac.zip](https://github.com/artur-faizov/AI-sessions-dashboard/releases/latest/download/ai-sessions-dashboard-mac.zip)
and move **AI Sessions Dashboard** to Applications. The app isn't notarized yet: on the
first launch right-click it → *Open* → *Open* (only once).

**Homebrew** (no *Open* step; the cask and formula live in this repo):

```bash
brew tap artur-faizov/ai-sessions-dashboard https://github.com/artur-faizov/AI-sessions-dashboard
brew trust artur-faizov/ai-sessions-dashboard   # Homebrew asks this for taps outside homebrew/*
brew install --cask ai-sessions-dashboard   # the app (Dock, Spotlight)
# or the command-line binary only:
brew install ai-sessions-dashboard && ai-sessions-dashboard
```

Then start **AI Sessions Dashboard** from Applications or Spotlight; it opens in your
browser. It updates itself (**⬆ update** in the header); `brew upgrade` works too.

</details>

<details>
<summary><b>🐧 Ubuntu / Debian</b></summary>

```bash
sudo apt install ./ai-sessions-dashboard_amd64.deb   # or _arm64.deb
```

Then start **AI Sessions Dashboard** from the app menu.

</details>

<details>
<summary><b>🪟 Windows</b></summary>

Run the setup: it installs for your user only (no admin rights) and adds a Start-menu
shortcut; remove it in *Apps & features*. If SmartScreen warns, click *More info* →
*Run anyway*.

It runs as an app in its own window: starting it again brings that window to the front,
and closing the window stops the dashboard.

</details>

<details>
<summary><b>🧩 JetBrains IDE</b></summary>

IntelliJ IDEA, PyCharm, GoLand, … 2023.3+: Settings → Plugins → Marketplace → search for
*AI Sessions Dashboard*, then open the *AI Sessions* tool window (bottom).

</details>

<details>
<summary><b>Updates</b></summary>

When a new release is out, an **⬆ update** button appears next to the version in the
header: it installs the new version and restarts the dashboard. Turn the check off in
Settings (gear icon) → *check for updates*.

</details>

Single binaries for every OS (`dashboard-mac-darwin`, `dashboard-lin-x64`,
`dashboard-lin-arm64`, `dashboard.exe`) are on the
[releases page](https://github.com/artur-faizov/AI-sessions-dashboard/releases/latest).

## Usage

Run it — the dashboard opens at http://localhost:8787 and finds your sessions by itself.
There is nothing to configure and no hooks to install in the agents.

1. Pick a session in the tree on the left; expand it to see its subagents.
2. The panel on the right lists every AI call of that session.
3. Click a call to see what triggered it: your prompt, or the tool command and its result.

![Subagents of a session](docs/screenshots/subagents.png)

![Details of one tool call](docs/screenshots/call-details.png)

Use **Filter** to narrow sessions by name, model, date, context or tokens, and the gear
icon for prices, alert sounds and data sources.

| Agent | Data it reads |
| --- | --- |
| Claude Code | `~/.claude/projects` |
| Codex (CLI, IDE, desktop) | `~/.codex` (`CODEX_HOME`) |
| OpenCode (1.x and 2.x) | `opencode.db` (auto-detected, or `--db <path>`) |
| GitHub Copilot CLI (deprecated: no longer developed) | `~/.copilot` (`COPILOT_HOME`) |

Options: `PORT=9000` sets the port, `--provider claude,codex` shows only the named agents.

### Launching Claude Code from Codex

If Codex starts a Claude Code session, you can [show it under the exact Codex
session that launched it](docs/orchestrators/ai-factory.md). The optional helper
also supports AI Factory queues with several workers. Ordinary launches keep
their usual place in the tree.

For independent workers, [tag each session with the same task ID](docs/orchestrators/ai-factory.md#group-independent-workers-by-task).
When a tagged session matches the current filters, the session table
header shows the current grouping. **Grouped by folder** is the default.
Click the button to switch to **Grouped by task** across directories.
Each session keeps its subagents.

### Claude Code status line

See the session in the Claude Code terminal, without the browser: the dashboard binary
has a `statusline` command for Claude Code's [status line](https://code.claude.com/docs/en/statusline).
Add to `~/.claude/settings.json`:

```json
{
  "statusLine": {
    "type": "command",
    "command": "ai-sessions-dashboard statusline",
    "refreshInterval": 5
  }
}
```

It prints `ctx 84k/1M 8% · $3.42 · 5.5M tok · 1 subagent: 1 busy · dashboard ↗`: the
live context, cost and tokens including subagents (at your dashboard prices), running
subagents and their state, and a link to the session in the dashboard (Cmd/Ctrl+click,
in terminals with OSC 8 links). Without a running dashboard it prints `dashboard off`.
The dashboard must be running; `refreshInterval` keeps subagent states current while
Claude waits.

- Command: `ai-sessions-dashboard` (Homebrew, .deb);
  `"/Applications/AI Sessions Dashboard.app/Contents/Resources/dashboard"` (macOS zip);
  `%LOCALAPPDATA%\Programs\AI Sessions Dashboard\dashboard.exe` (Windows); or a release binary
- Flags: `--url http://localhost:9000` (or env `AI_SESSIONS_URL`; default: finds it on
  8787…8807), `--link=url|none`, `--no-color` (or `NO_COLOR`), `--timeout 300ms`
- Optional skill: copy `claude-code/skills/ai-sessions` to `~/.claude/skills/`, then ask
  `/ai-sessions what did my subagents cost?`

## Documentation

- [Reference](docs/REFERENCE.md) — columns and numbers explained, alerts, building
  binaries and the plugin, per-provider details
- [Herdr panel](herdr/RECIPE.md) — the `ai-sessions` mod for [Herdr](https://herdr.dev)

## License

[MIT with the Commons Clause](LICENSE.md) — free to use, including at work; selling the
software is not allowed.
