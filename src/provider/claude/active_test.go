package claude

import (
	"path/filepath"
	"strings"
	"testing"
)

// reqLine is assistantLine with a requestId, as real transcripts write it:
// the call then runs from the input line that sent it.
func reqLine(uuid, ts, model string, in, out, cr, cw int64, blocks string) string {
	return strings.Replace(assistantLine(uuid, ts, model, in, out, cr, cw, blocks),
		`"type":"assistant",`, `"type":"assistant","requestId":"req-`+uuid+`",`, 1)
}

// A background subagent works while the human types the next message: that
// part of the wait is not subtracted from the session's duration.
func TestClaudeDurKeepsWaitWhileSubagentWorks(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "main.jsonl"),
		userLine("u1", "2026-09-03T10:00:00.000Z", "start"),
		reqLine("a1", "2026-09-03T10:00:10.000Z", "m1", 10, 5, 0, 0,
			`{"type":"tool_use","id":"call_1","name":"Agent","input":{"run_in_background":true}}`),
		userToolResultLine("u2", "2026-09-03T10:00:11.000Z", "call_1", "launched"),
		reqLine("a2", "2026-09-03T10:00:12.000Z", "m1", 10, 5, 0, 0, textBlock),
		// waited 10:00:12..10:10:00, the subagent busy until 10:08:00
		userLine("u3", "2026-09-03T10:10:00.000Z", "next"),
		reqLine("a3", "2026-09-03T10:10:05.000Z", "m1", 10, 5, 0, 0, textBlock),
		// waited 10:10:05..10:30:00, nothing running
		userLine("u4", "2026-09-03T10:30:00.000Z", "more"),
		reqLine("a4", "2026-09-03T10:30:05.000Z", "m1", 10, 5, 0, 0, textBlock),
	)
	sub := filepath.Join(dir, "main", "subagents")
	writeLines(t, filepath.Join(sub, "agent-bg.jsonl"),
		userLine("u9", "2026-09-03T10:00:11.000Z", "sub prompt"),
		reqLine("a9", "2026-09-03T10:05:00.000Z", "m1", 50, 8, 0, 0,
			`{"type":"tool_use","id":"call_9","name":"Bash","input":{"command":"make"}}`),
		userToolResultLine("u10", "2026-09-03T10:07:00.000Z", "call_9", "ok"),
		reqLine("a10", "2026-09-03T10:08:00.000Z", "m1", 50, 8, 0, 0, textBlock),
	)
	writeLines(t, filepath.Join(sub, "agent-bg.meta.json"),
		`{"agentType":"general-purpose","description":"bg","toolUseId":"call_1"}`)

	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	main, bg := findNode(roots, "main"), findNode(roots, "agent-bg")
	if main == nil || bg == nil || bg.Parent != "main" {
		t.Fatalf("tree: %s", jdump(roots))
	}
	const wall = 30*60_000 + 5_000
	const wait = 2*60_000 + (19*60_000 + 55_000)
	if main.Wait != wait || main.Dur != wall-wait {
		t.Fatalf("main dur %d wait %d, want %d %d", main.Dur, main.Wait, wall-wait, wait)
	}
	if bg.Wait != 0 || bg.Dur != 7*60_000+49_000 {
		t.Fatalf("subagent dur %d wait %d", bg.Dur, bg.Wait)
	}
}

// The human's message is in the transcript but the reply is not yet: the
// wall time already runs to the message, so the wait up to it is subtracted
// at once instead of when the reply lands.
func TestClaudeDurPendingHumanInput(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "main.jsonl"),
		userLine("u1", "2026-09-03T10:00:00.000Z", "start"),
		reqLine("a1", "2026-09-03T10:00:10.000Z", "m1", 10, 5, 0, 0, textBlock),
		// an hour later the human answers; the request is in flight
		userLine("u2", "2026-09-03T11:00:10.000Z", "next"),
		`{"type":"user","uuid":"u3","isMeta":true,"timestamp":"2026-09-03T11:00:10.050Z","cwd":"/home/x/proj","sessionId":"s1","message":{"role":"user","content":"<system-reminder>x</system-reminder>"}}`,
	)
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	n := findNode(roots, "main")
	if n == nil || n.Wait != 3600_000 || n.Dur != 10_050 {
		t.Fatalf("dur %d wait %d, want 10050 3600000: %s", n.Dur, n.Wait, jdump(roots))
	}
}
