# Orchestrators — how agents run "from outside"

[Link Claude Code to its Codex parent](ai-factory.md) when your AI Factory
controls the launch. The helper records the two session IDs, so the dashboard can
show the relationship today. The task grouping below is a separate proposal.

An orchestrator (bb, and later others) starts coding agents (Claude Code, Codex,
…) for a *task* and may run many agent sessions for one task: follow-ups,
forks, resumes, child workers, one git worktree per thread. The dashboard
reads the agents' own logs, so it sees each of these sessions as an unrelated
top-level session in an odd project folder, and may count copied history twice.

Per-orchestrator notes:

- [bb](bb.md) — tested live 2026-12-07 (bb-app 2026 build, Claude Code 2.1.337).

For systems you control, [explicit task IDs](ai-factory.md#group-independent-workers-by-task)
already group independent workers across directories without guessing from paths.
The following plan covers automatic detection for other orchestrators.

## Plan: an orchestrator layer above sessions

Goal: show the orchestrator's *task* (bb thread) as the unit, sum all agent
sessions that worked on it, and keep the raw per-session view available.

1. **Fix generic double counting first** (agent-level, not orchestrator-level).
   Claude Code forks copy the source transcript into the new session file
   (`forkedFrom` on each copied line, a `derived-from` line naming the
   source). Copied lines must not be counted again. This is a bug for any
   user of `--fork-session`, with or without an orchestrator.
2. **Detection per session, automatic.** Each orchestrator adapter answers
   "is this session mine, and which task/parent/repo is it?" from cheap
   signals in the transcript (git branch, cwd, injected skills) and, when
   present, from the orchestrator's own store (bb: `~/.bb/bb.db`). Output per
   session: `orch` (e.g. `bb`), `task` (bb thread id), `taskTitle`,
   `parentTask`, `repo` (real repo dir instead of the worktree path).
3. **View toggle in the top bar**: "Sessions" (today) vs "Tasks" (group by
   `orch`+`task`, child tasks nested under parent tasks, sums over all
   sessions of the task). Auto-select "Tasks" is not needed: detection is
   automatic, the toggle only changes grouping; non-orchestrated sessions stay
   as they are in both modes.
4. **Adapter interface** so new orchestrators are one file each:
   `Detect(session) (Tag, bool)` + optional `LoadStore()` for the
   orchestrator's DB/API (bb also has an HTTP API on `127.0.0.1:38886`).
