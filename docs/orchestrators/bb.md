# bb (get-bb/bb) — findings

bb ("the agent IDE that builds itself", MIT, https://github.com/get-bb/bb) is a
local server + host daemon + web/desktop app + `bb` CLI that runs coding
agents as host processes. Tested 2026-12-07 in a Docker (Colima) container,
Debian bookworm, Node 24, `bb-app@latest`, Claude Code 2.1.337, model Haiku.

## Reproducing the test setup

```Dockerfile
FROM node:24-bookworm
RUN apt-get update && apt-get install -y git python3 build-essential jq procps
RUN npm i -g @anthropic-ai/claude-code
# npm 12 refuses --allow-scripts in project installs: put them in package.json
RUN mkdir /opt/bb && cd /opt/bb && echo '{"name":"bbhost","private":true,"allowScripts":{"better-sqlite3":true,"node-pty":true,"@parcel/watcher":true}}' > package.json && npm i bb-app@latest
ENV PATH=/opt/bb/node_modules/.bin:$PATH
```

```bash
docker run -d --name bbt -e CLAUDE_CODE_OAUTH_TOKEN=… bbtest sleep infinity   # token: `claude setup-token` (interactive, run it in a real terminal)
# in the container: make a git repo, then
echo '{"hasCompletedOnboarding":true}' > ~/.claude.json
nohup bb-app > /tmp/bb.log 2>&1 &          # server :38886, host daemon :38887, data ~/.bb
bb project create --name demo --root /work/demo --json
bb thread spawn --project <proj> --provider claude-code --model claude-haiku-5-5 \
  --new-environment worktree --title t1 --prompt "…" --json
bb thread wait <thr>; bb thread tell <thr> "…"; bb thread fork <thr> --json
bb thread spawn … --parent-thread <thr>    # child "worker" thread
```

`--new-environment personal` only works in bb's built-in "Personal" project.
The dashboard binary can be cross-built (`GOOS=linux GOARCH=arm64 go build
./cmd/dashboard`), copied in and queried at `localhost:8787/api/tree`.

## How bb runs Claude Code

- Provider plugin `provider-claude-code` bundles the Claude Agent SDK, which
  spawns the `claude` CLI with `--output-format stream-json --input-format
  stream-json` (`entrypoint: "sdk-cli"` in the transcript). Binary override:
  `BB_CLAUDE_CODE_EXECUTABLE`; auth: `CLAUDE_CODE_OAUTH_TOKEN` /
  `ANTHROPIC_API_KEY`.
- Config dir is the normal one: `$CLAUDE_CONFIG_DIR` or `~/.claude`, so
  transcripts land in `~/.claude/projects/<slug>/<session>.jsonl` and the
  dashboard finds them without any change.
- The SDK's `SessionStore` (temp `claude-resume-*` config dir) is used only
  for bb's fork operation, reading from the real `~/.claude/projects`.

## What the dashboard sees (and why it looks messy)

| bb action | Claude transcripts | Dashboard today |
|---|---|---|
| spawn thread (worktree env) | new session, cwd `~/.bb/plugins/environment-git-worktree/host-data/worktrees/<thr>-1/<repo>` | top-level session, project = that worktree path (one "project" per thread) |
| `thread tell` (follow-up) | same session file appended | fine |
| `thread fork` | **new session file that copies the whole source history** (each copied line has `forkedFrom:{sessionId,messageUuid}`; a `{"type":"derived-from","sessions":[{"id":<src>,"via":"fork"}]}` line); same worktree as the source | second top-level session; **copied calls counted twice** (test: 1401 output tokens shown vs 867 real). **Fixed** on `bb-support`: copies of a source still on disk are dropped (`dropForkCopies`); after a real fork turn the tree sums to 1234 = unique calls. A fork with no own turn yet is hidden as empty. |
| spawn with `--parent-thread` | separate session in its own worktree | unrelated top-level session, not linked to parent |

Gotcha: `bb thread tell` right after `fork` may be queued ("steered") and run
later; `bb thread wait` can return idle before it runs.

## Detection signals (automatic, no toggle needed to *detect*)

In the transcript, per session:

- `gitBranch` = `bb/<title-slug>-<thread id>` (e.g. `bb/t1-thr_6c9kedqwwm`) — worktree threads.
- `cwd` contains `/.bb/plugins/environment-git-worktree/host-data/worktrees/thr_…`.
- worktree's `.git` file: `gitdir: <repo>/.git/worktrees/<name>` → real repo dir.
- `skill_listing` attachment lists `bb-global-skills:*` skills and the system
  prompt mentions `BB_THREAD_ID` — present for every bb thread, worktree or not.

In bb's store `~/.bb/bb.db` (SQLite, WAL; open read-only):

- `threads(id, project_id, environment_id, provider_id, title, parent_thread_id, source_thread_id, origin_kind['fork'], lifecycle_owner_thread_id, …)`
- `events(thread_id, provider_thread_id, …)` — `provider_thread_id` is the
  Claude session id → maps sessions to bb threads exactly.
- `environments(id, path, branch_name, is_worktree, owner_thread_id, …)`,
  `projects` + `project_sources(path)` → real repo path and project name.

bb also exposes HTTP/WebSocket on `127.0.0.1:38886` (CLI uses it via
`BB_SERVER_URL`) and an MCP endpoint at `/mcp` when that plugin is enabled.

## Not tested yet

Codex/other providers under bb, bb on multiple machines (`bb connect`; remote
transcripts are on the remote host), ACP agents and the experimental "bb
harness" (no Claude transcript at all), bb on macOS host.
