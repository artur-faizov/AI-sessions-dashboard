# Show Claude Code under the Codex session that launched it

Use the [Python helper](../../scripts/claude_child.py) when you control the launch.
It records the two session IDs locally. The dashboard can then nest Claude Code
under the right Codex session even when several workers start at once in the
same directory, or a worker runs in a different checkout.

Both providers must be enabled and both histories readable by the same dashboard.
Keep session history enabled. Registration works while the dashboard is offline.

## Direct launch

From a Codex shell, run the helper with Python 3.9 or later. It uses the standard
library and expects `claude` on your `PATH`. The examples use the repository root.

```sh
python3 scripts/claude_child.py -- -p 'Review the changes in this checkout.'
```

The helper reads `CODEX_THREAD_ID`, generates a fresh UUID, records the pair
and prints `claude:<uuid>` to stderr. It then starts `claude --session-id <uuid>`
with the arguments after `--`. If registration fails, the launch stops.
To supply the parent explicitly, put `--parent "$parent_id"` before `--`.

The wrapper supports fresh print sessions starting with `-p` or `--print`.
For custom options use the registration command below. Pass raw lowercase
UUIDs to the helper, without the API prefixes `codex:` and `claude:`.

## Queued AI Factory jobs

Capture the parent on the **dispatching** side. A worker may have a different
`CODEX_THREAD_ID` or none at all. Generate one child ID per launch and save it
with the parent in the queue's durable attempt record.

```python
import os
import subprocess
import sys
import uuid

# Dispatcher: include these fields in the job sent to the worker.
attempt = {
    "parent_id": os.environ["CODEX_THREAD_ID"],
    "child_id": str(uuid.uuid4()),
}

# Worker: use the saved fields after claiming the attempt.
def run(attempt, prompt):
    subprocess.run([
        sys.executable, "scripts/claude_child.py",
        "--parent", attempt["parent_id"], "--register", attempt["child_id"],
    ], check=True)
    subprocess.run([
        "claude", "--session-id", attempt["child_id"], "-p", "--", prompt,
    ], check=True)
```

`--register` records a link without starting Claude. Workers can register
concurrently. Repeating the same registration is safe. The helper refuses to
assign an existing child to a different parent.

If a worker crashes, check whether it already launched Claude before retrying.
Registration alone never proves that Claude ran. A new launch gets a new child
ID. A resumed session keeps its original link.

## Verify the relationship

Expand the Codex row in the dashboard, or use the dashboard URL and the raw
UUIDs from the attempt record. This check uses `curl` and `jq`.

```sh
dashboard=http://localhost:8787
curl -fsS "$dashboard/api/session/claude:$child_id" |
  jq -e --arg parent "codex:$parent_id" \
    '.session.parent == $parent and .path[-1] == $parent'
```

The check returns `true` even if the parent is itself a Codex subagent.
`/api/tree` shows the Claude session once, with its own subagents. Ancestor token
totals include the linked subtree. Select the Claude row for its calls. The
link adds no entry to the Codex call log and keeps provider exports separate.

The dashboard reads links on the next tree build. Requests can share a cached
tree for one second. A missing session can return 404 until its history appears.
If a session stays separate, check the IDs, data sources and file path below.
Only a top-level Claude session can move. Existing native parentage takes
precedence. The dashboard never guesses from a title, path, prompt or timestamp.

## Local file and opt-out

The helper and dashboard share `session-links.json` in the dashboard config
directory. To use a different file, set `AI_SESSIONS_LINKS_FILE` to the same
absolute path for both processes before starting them.

| System | Default directory |
| --- | --- |
| macOS | `~/Library/Application Support/ai-sessions-dashboard` |
| Linux | `$XDG_CONFIG_HOME/ai-sessions-dashboard` or `~/.config/ai-sessions-dashboard` |
| Windows | `%APPDATA%\ai-sessions-dashboard` |

The JSON file contains only the format version and pairs of qualified session
IDs. A separate `.lock` file coordinates writers.

```json
{
  "version": 1,
  "links": [
    {
      "parent": "codex:11111111-1111-4111-8111-111111111111",
      "child": "claude:22222222-2222-4222-8222-222222222222"
    }
  ]
}
```

The dashboard ignores a missing, unreadable or malformed file, an unsupported
version, or a file larger than 4 MiB. Conflicting parents leave the child separate.

For future independent sessions, launch Claude directly. To turn off all links,
pause registrations and move the file aside. The original histories stay intact.
