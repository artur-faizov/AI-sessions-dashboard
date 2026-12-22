# AI Sessions Dashboard — HTTP API

This page is for AI agents and scripts. The web page at `/` is a JS app; read
the JSON endpoints below instead of parsing its HTML. Everything is local and
read-only unless marked POST. Also served at `/api`, `/llms.txt`, and at `/`
for any request whose `Accept` header does not include `text/html`.

## Ids

Session and message ids are qualified as `<provider>:<own id>`, e.g.
`claude:1a48…`, `opencode:ses_…`, `codex:…`, `copilot:…`, `folder:…`.
A dashboard link `http://HOST/#session=<id>` names a session: URL-decode the
part after `session=` and use it with the endpoints below. A link copied from
a popup also names one item of that session (URL-decode the value too):

- `&call=<message id>` — one AI call: what preceded it and its reply
  `GET /api/trigger/<message id>`; its numbers are the entry with that `mid`
  in `GET /api/calls/<session id>`
- `&context=<message id>` — the composition of that call's input context:
  `GET /api/context/<message id>` (the start context is the first call's)
- `&turn=<k>` — one exchange: the entry with that `k` in
  `GET /api/turns/<session id>`, full texts via its `first_mid` / `last_mid`
- `&span=<start>` — one tool run, wait or subagent: the entry of `segs` in
  `GET /api/calls/<session id>` whose `start` (ms epoch) equals it
- `&usage=tree|table` — the skills, subagents and hooks pane of that session:
  `GET /api/usage/<session id>`

## Find a session (also a subagent) by id

`GET /api/session/<id>` — `{session, path}`: the session node (same shape as
in `/api/tree`, children included) and the ids of its ancestors, root first.
`<id>` may be qualified or bare (`1a48…`); a bare id is looked up in every
provider. Returns 404 when no such session is in the tree.

Native subagent launches can also appear as `sub` in the parent's
`/api/calls` segments. For an explicit Codex → Claude Code link, check that
`session.parent` and the last id in `path` both equal the qualified Codex id.
The linked session contributes to its ancestors' `subtree` and `bymodel`.
The dashboard adds no call or wait segment. Calls, durations and exports
stay specific to each provider. See `docs/orchestrators/ai-factory.md` in
the repository for the launch and registration commands.

AI Factory sessions may also have `task` (an exact, scoped task ID), `taskTitle`
and `role`. The task view groups roots across directories by `task`. It adds
no synthetic sessions to this API. When a root has no tag and its descendants
identify a single task, the root also carries that task ID. A role belongs to
the session it describes.

## Endpoints

- `GET /api/tree[?beats=<ms>]` — array of root sessions with nested
  `children` (subagents). Node fields: `id`, `parent`, `title`, `agent`,
  `model`, `dir` (project dir), `prov`, `created`/`updated` (ms epoch),
  `active`, `state` (`busy`|`ask`|`perm`|`idle`, live sessions only), `dur`
  (active ms: wall time minus `wait`), `wait` (ms the session waited for the
  human — from the end of a call to the start of the next human-triggered
  call — while none of its subagents, at any depth, was busy in an exchange;
  omitted when 0; wall time = `dur` + `wait`),
  tokens `in`/`out`/`reason`/`cr` (cache read)/`cw` (cache write), `maxctx`
  (largest call context), `startctx` (context of the session's own first AI
  call = `calls[0].ctx` of `/api/calls/<id>`: system prompt, tools,
  instructions; omitted when unknown, not summed into `subtree`),
  `subtree` (token sums over the node and descendants), `bymodel`,
  `beats` ([start,end] ms of each AI call; from `?beats=` on, default the
  last ~day), `source`. Requests within a second of each other share one
  build of the tree, so the data is at most ~1 s behind the providers.
- `GET /api/session/<id>` — one session, see above.
- `GET /api/calls/<session id>` — `{calls, segs}`. `calls`: every AI call of
  the session: `mid` (message id), `time`, `in`/`cr`/`cw`/`out`/`reason`,
  `ctx` (context size), `hu` (human trigger: `text`|`question`|`approval`|
  `image`|``), `ask`, `model`, `dur`, `end`. `segs` (when supported): spans
  between calls, `kind` = `tool`|`human`|`sub`|`ai`, `start`, `end`, `mid`
  (call that issued it), `name` (tool or subagent type), `sub` (subagent
  session id), `input`, `output`, `err`, `run` (still running; for a `sub` span: its
  Agent/Task launch has no result yet).
- `GET /api/turns/<session id>` — `{turns}`: the session's calls grouped into
  exchanges. An exchange starts at a call with `hu` set (or at the first
  call) and runs up to the next one: the human's message, the AI's work, its
  answer. Per exchange: `k` (1-based), `first`/`last` (0-based indexes
  into the `calls` of `/api/calls` — valid only for a response taken at the
  same moment, as a live session gains calls), `first_mid`/`last_mid` (the
  stable references to those calls), `n` (calls), `hu` (of the first
  call), `ask` (some call asked the human), `start` (ms epoch), `dur` (wall
  time from the first call's start to the last call's end), `ctx_in` (the
  first call's context: when the human's message reached the AI), `ctx` (the
  last call's context: at the end of the exchange), `you` / `ai` — one line (≤300 chars, empty when none) of
  the first call's trigger `parts` / the last call's `reply` from
  `/api/trigger`; full texts: `/api/trigger/<first_mid|last_mid>`.
- `GET /api/usage/<session id>` — `{items, skills}`: skills, subagents and
  hooks of the session and all its descendants, in time order, taken only
  from the records (no guessing). Per item: `kind`
  (`skill`|`agent`|`hook`|`skillfile`), `name` (skill name, subagent type,
  hook name; for `skillfile` the skill), `time`, `via` (skill: `tool` — the
  agent called the skill tool, `slash` — typed as a slash command, `read` —
  the agent read its SKILL.md; hook: its event), `detail` (slash command
  args, the read command, hook command/output), `mid` (the issuing call),
  `sub` (launched subagent), `err`, `session`/`agent` (the session the item
  was recorded in and its agent type or title), `depth` (0 = the session
  asked for). A `skillfile` is a file read (`via` `read`) or searched
  (`via` `search`, Grep/Glob) by its absolute path inside the directory of a
  skill loaded anywhere in the tree (Claude Code records that directory);
  `file` is its path relative to the skill directory, `lines` the range of a
  partial read. Relative paths (after `cd`) are not counted. `skills`: the
  loaded skills `{name, dir, files}`, `files` the files in the directory now
  (empty when it cannot be read here). Hooks: Claude Code only, and only runs
  it recorded.
- `GET /api/prompt/<session id>` — `{texts}`: the session's first prompt(s).
- `GET /api/trigger/<message id>` — what preceded an AI call: `case`
  (`user` — a human message or answer; `assistant` — the AI's own previous
  step, incl. tool results it got back; `start` — nothing, the session's
  first call), `time`, `parts` (text parts `{kind,text,cut}` and tool parts
  `{kind,tool,status,input,output,cut_i,cut_o}`), `reply` (what the call
  showed the human). Long texts are clipped (`cut`).
- `GET /api/context/<message id>` — composition of the call's input context:
  `{mid, ctx, items:[{kind,label,tokens,est,text,cut}]}`; 404 `not_available`
  / `not_supported` when it cannot be told (only a session's first call).
  Optional: `capturable: true` — `POST /api/capture/<mid>` can capture the
  real prefix of this call; `capture: {time (ms epoch), tool, version, model,
  dir}` — the items include a stored capture of the session's folder (a fresh
  session's prefix, scaled to fit `ctx`), not only inferred `hidden` tokens.
- `GET /api/prices` — token prices the page computes costs with, $ per 1M
  tokens: `{cost:{in|out|reason|cw|cr:{on,price}}, mcost:{<model>:{<field>:
  price}}, saved, ver}`. `cost` is the global price per token kind (`on`:
  counted in costs or not); `mcost` overrides it per model (model names as in
  the tree's `model`/`bymodel`). `saved: false` = defaults, nothing stored yet.
- `GET /api/db` — data sources per provider (`provider`, `path`, `found`,
  `enabled`, …).
- `GET /api/update` — current/latest version info.
- `GET /api/browse?path=<dir>` — sub-directories of a dir (folder picker).
- POST `/api/export` — writes each listed **top-level** session, with all its
  subagents, as one file into `dir` (existing files are never overwritten).
  Body (`Content-Type: application/json` is required):
  `{"ids":["claude:…"],"dir":"/abs/path","names":{"claude:…":"my title"}}`
  (`names` optional: titles to store). Reply:
  `{ok, dir, written:[ids], skipped:[ids already there], errors:[{id,error}]}`.
  The folder is then shown by the `folder` provider. Each file keeps what the
  page shows for those sessions: calls, prompts, triggers, tool/human-wait/
  subagent spans (`segs`) and the first call's context composition, when the
  source provider can tell them; imported sessions serve them back through
  `/api/calls` and `/api/context`. With `"dryRun":true` nothing is written and
  `dir` is not needed: the reply is `{ok, sizes:{id: bytes}, total,
  errors:[{id,error}]}`, the exact size of each file an export would write.
- POST `/api/capture/<message id>` — capture the real prefix (system prompt,
  instruction files, skills, tool schemas) of a session's first call: runs the
  tool once headless in the session's folder against a record-only fake API on
  127.0.0.1 (no tokens spent, the user's config is not touched; a few seconds,
  at most a minute), stores the result and replies like `GET /api/context`
  with `capture` filled. Needs the header `X-Dashboard: 1` or
  `Content-Type: application/json`. opencode only for now; 404
  `not_supported` / `not_available`, 500 `{error}` when the run fails.
- POST `/api/db` (JSON) — change a provider's data source:
  `{"provider","path"}` | `{"provider","reset":true}` |
  `{"provider","enabled":bool}` (hide/show the provider in the tree).

- POST `/api/prices` (JSON) — change prices; an open page picks the change up
  within seconds. Only what you send changes:
  `{"cost":{"in":{"price":3},"cr":{"on":false}}}`,
  `{"mcost":{"claude-opus-5-5":{"in":5,"out":25},"old-model":null}}`
  (`null` deletes an override; a field set to `null` deletes just that field),
  `{"reset":true}` (back to defaults). Reply: the new prices, as GET.
- `GET /api/settings` — the page's own settings (filters, time span, alerts,
  data source paths, language), kept in the user's config dir so they are the
  same whatever port the dashboard runs on: `{saved, items:{<key>: <string>}}`
  (values are the page's localStorage strings, mostly JSON).
- POST `/api/settings` (JSON) — `{"items":{"key":"value","other":null}}`
  merges (`null` deletes); `{"replace":true,"items":{…}}` replaces all. Open
  pages pick changes up on reload.

Examples:

```sh
curl -s localhost:PORT/api/session/claude:1a48…
curl -s localhost:PORT/api/calls/claude:1a48…
curl -s -X POST localhost:PORT/api/export -H 'Content-Type: application/json' \
  -d '{"ids":["claude:1a48…"],"dir":"/tmp/sessions"}'
curl -s -X POST localhost:PORT/api/prices -H 'Content-Type: application/json' \
  -d '{"mcost":{"claude-opus-5-5":{"in":5,"out":25,"cr":0.5,"cw":6.25}}}'
```

Errors are JSON `{"error": …}`; `db_not_found` (503) means a provider's data
is missing.

## Typical flow

1. `GET /api/session/<id from the link>` → node, `path`, `children`.
2. `GET /api/calls/<id>` → calls and tool/subagent spans (`segs[].sub`);
   `GET /api/turns/<id>` → the same calls as human↔AI exchanges.
3. `GET /api/trigger/<mid>` / `GET /api/context/<mid>` for one call's details.
