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

## Group independent workers by task

Use a task tag when a factory launches several peers. Use a parent link only
when one session actually launches another. You can combine both. For example,
a planner and a reviewer can be independent sessions on one task while the
planner's Claude worker remains nested under it.

The session table header shows a grouping button only when at least one
tagged session or subagent passes the current filters. The button shows
the current grouping.
**Grouped by folder** means sessions are grouped by directory. Click the
button to switch to **Grouped by task**, which groups sessions by exact task
ID across worktrees and directories. Each task heading shows the task name
in bold or the task ID if the name is missing. A path follows the name
only when all sessions in that group share a working directory. Sessions
without a task appear together under **No task** after the task groups.
Click again to return to the folder view.

To open the dashboard in task view from a pipeline, append `?group=task`
to its URL, for example `http://localhost:8788/?group=task`. The link shows
all tasks that match the current filters. If filters hide every tagged session,
the dashboard switches to folders and hides the button. When a tagged session
matches again, the dashboard restores the grouping you selected.

### Register each role

Create a stable ID on the dispatcher and include it in every attempt record.
Use an immutable factory, project and task key such as `build-east/catalog/42`
if task numbers repeat across projects. A globally unique task UUID also works.
The group key excludes role, attempt number, branch and checkout path.

Run the following on the machine with the session histories. Keep both
`scripts/tag_session.py` and `scripts/claude_child.py` together. The first
command expects the planner's Codex thread UUID in `CODEX_THREAD_ID`. The
second expects the reviewer's Claude Code session UUID in `reviewer_id`.

```sh
task=build-east/catalog/42
title='Fix the product search'
python3 scripts/tag_session.py --session "codex:$CODEX_THREAD_ID" \
  --task "$task" --title "$title" --role Planner
python3 scripts/tag_session.py --session "claude:$reviewer_id" \
  --task "$task" --title "$title" --role Reviewer
```

Both commands register metadata only. For a queue worker, pass the saved
provider and session UUID from the actual launch, or reserve a fresh UUID and
use that same UUID for launch. Parallel registrations are safe. On retry,
repeat the exact registration or tag the new session with the same task ID.
A session belongs to one task. A coordinator covering many tasks should use a
separate root session per task if it needs separate totals.

Use the same title for all roles. Equal titles with different IDs stay separate.
When an untagged root has descendants identifying just one task, it follows them
into that group. An explicit root tag takes priority. A tree with several
different descendant tasks and no root tag stays under **No task**. Each tree
counts once. Roles stay on the sessions that performed them.

### Storage and verification

The helper uses `session-tasks.json` in the same dashboard config directory as
the links file. To override it, set `AI_SESSIONS_TASKS_FILE` to the same absolute
path for the dashboard and the helper. The two metadata files are independent.

```json
{
  "version": 1,
  "tasks": [
    {
      "session": "claude:22222222-2222-4222-8222-222222222222",
      "task": "build-east/catalog/42",
      "title": "Fix the product search",
      "role": "Reviewer"
    }
  ]
}
```

Use a qualified `codex:` or `claude:` session UUID and a nonempty task ID.
Title and role are optional. Task and title allow up to 200 characters each,
role up to 80. Avoid leading or trailing whitespace, control characters and
sensitive information. The file limit is 4 MiB.

```sh
curl -fsS "$dashboard/api/session/claude:$reviewer_id" |
  jq -e --arg task "$task" '.session.task == $task and .session.role == "Reviewer"'
```

To disable grouping, pause registrations and move the tasks file aside.
After the next refresh with no tagged sessions the button disappears.
