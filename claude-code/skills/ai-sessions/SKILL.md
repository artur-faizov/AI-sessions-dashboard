---
name: ai-sessions
description: Answer questions about this or other AI agent sessions (cost, tokens, context, subagents, tool calls, what triggered a call) from the local AI Sessions Dashboard. Use when the user asks what a session or its subagents cost or are doing.
argument-hint: "[question]"
allowed-tools: Bash(curl:*)
---

Answer from the AI Sessions Dashboard, a local read-only HTTP server.

1. Find it: `$AI_SESSIONS_URL` if set, else the first of `http://localhost:8787` …
   `:8807` whose `/api/prices` returns JSON with a `cost` key (`curl -s -m 1`).
   If none answers, say the dashboard isn't running (start *AI Sessions Dashboard*) and stop.
2. Read `GET /api/help` once: it documents every endpoint and field.
3. This session is `claude:${CLAUDE_SESSION_ID}`: start with
   `GET /api/session/claude:${CLAUDE_SESSION_ID}` unless the question names another
   session (a dashboard link `…/#session=<id>` names one).
4. Costs: price each model of `bymodel` with `/api/prices` as `/api/help` describes.

Answer briefly, and end with the session's dashboard link `<url>/#session=<id>`.

Question: $ARGUMENTS
