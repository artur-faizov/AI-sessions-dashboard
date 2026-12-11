package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
)

func writeLive(t *testing.T, p *Provider, status, waitingFor string) {
	t.Helper()
	writeLines(t, filepath.Join(p.liveDir(), "1.json"),
		fmt.Sprintf(`{"pid":%d,"sessionId":"s1","status":%q,"waitingFor":%q,"statusUpdatedAt":1}`,
			os.Getpid(), status, waitingFor))
}

func TestClaudeLiveState(t *testing.T) {
	const ask = `{"type":"tool_use","id":"call_q","name":"AskUserQuestion","input":{"question":"which?"}}`
	const bash = `{"type":"tool_use","id":"call_b","name":"Bash","input":{"command":"ls"}}`
	cases := []struct {
		name, status, waitingFor, block, want string
	}{
		{"busy", "busy", "", textBlock, provider.StateBusy},
		{"idle", "idle", "", textBlock, provider.StateIdle},
		{"question", "waiting", "permission prompt", ask, provider.StateAsk},
		{"permission", "waiting", "permission prompt", bash, provider.StatePerm},
		{"elicitation", "waiting", "input needed", textBlock, provider.StateAsk},
		{"own dialog", "waiting", "dialog open", textBlock, provider.StateIdle},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, dir := claudeFixture(t, "-home-x-proj")
			writeLines(t, filepath.Join(dir, "s1.jsonl"),
				userLine("u1", "2026-09-03T13:28:27.000Z", "do it"),
				assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, c.block))
			writeLive(t, p, c.status, c.waitingFor)
			roots, err := p.BuildTree(claudeParseMS("2026-09-03T13:28:29.000Z"))
			if err != nil {
				t.Fatal(err)
			}
			if n := findNode(roots, "s1"); n == nil || n.State != c.want {
				t.Fatalf("state %q, want %q", n.State, c.want)
			}
		})
	}
}

func TestClaudeLiveStateNeedsActiveAndLiveFile(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.000Z", "do it"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, textBlock))
	roots, err := p.BuildTree(claudeParseMS("2026-09-03T13:28:29.000Z"))
	if err != nil {
		t.Fatal(err)
	}
	if n := findNode(roots, "s1"); n.State != "" {
		t.Fatalf("no live file: state %q, want empty", n.State)
	}
	writeLive(t, p, "busy", "")
	roots, err = p.BuildTree(claudeParseMS("2026-09-03T15:00:00.000Z"))
	if err != nil {
		t.Fatal(err)
	}
	if n := findNode(roots, "s1"); n.State != "" {
		t.Fatalf("inactive session: state %q, want empty", n.State)
	}
}

func TestClaudeRunningToolSegOnlyWhileLive(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.000Z", "do it"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0,
			`{"type":"tool_use","id":"call_r","name":"Read","input":{"path":"x"}}`),
		userToolResultLine("u2", "2026-09-03T13:28:29.000Z", "call_r", "body"),
		assistantLine("a2", "2026-09-03T13:28:30.000Z", "m1", 10, 5, 0, 0,
			`{"type":"tool_use","id":"call_b","name":"Bash","input":{"command":"sleep 60"}}`))
	segs, err := p.SessionSegments("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 1 || segs[0].Name != "Read" || segs[0].Run {
		t.Fatalf("not live: segs = %+v", segs)
	}
	writeLive(t, p, "busy", "")
	segs, err = p.SessionSegments("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 2 || !segs[1].Run || segs[1].Input != "sleep 60" || segs[1].Start != claudeParseMS("2026-09-03T13:28:30.000Z") {
		t.Fatalf("live: segs = %+v", segs)
	}
}

// A subagent span runs only while its Agent tool_use waits for a result and
// the session's process is live; a finished subagent never shows as running.
func TestClaudeSubagentSegRunsOnlyWhileLaunchOpen(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	launch := func(id string) string {
		return fmt.Sprintf(`{"type":"tool_use","id":%q,"name":"Agent","input":{}}`, id)
	}
	main := []any{
		userLine("u1", "2026-09-03T13:28:27.000Z", "do it"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, launch("call_done")),
		userToolResultLine("u2", "2026-09-03T13:29:00.000Z", "call_done", "report"),
		assistantLine("a2", "2026-09-03T13:29:01.000Z", "m1", 10, 5, 0, 0, launch("call_open")),
	}
	writeLines(t, filepath.Join(dir, "s1.jsonl"), main...)
	sub := filepath.Join(dir, "s1", "subagents")
	for _, ag := range [][3]string{{"done", "call_done", "13:28:29"}, {"open", "call_open", "13:29:02"}} {
		writeLines(t, filepath.Join(sub, "agent-"+ag[0]+".jsonl"),
			userLine("u"+ag[0], "2026-09-03T"+ag[2]+".000Z", "sub"),
			assistantLine("a"+ag[0], "2026-09-03T"+ag[2]+".500Z", "m1", 50, 8, 0, 0, textBlock))
		writeLines(t, filepath.Join(sub, "agent-"+ag[0]+".meta.json"),
			fmt.Sprintf(`{"agentType":"Explore","toolUseId":%q}`, ag[1]))
	}
	runs := func() map[string]bool {
		segs, err := p.SessionSegments("s1")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, g := range segs {
			if g.Kind == provider.SegSub {
				out[g.Sub] = g.Run
			}
		}
		return out
	}
	if got := runs(); got["agent-done"] || got["agent-open"] || len(got) != 2 {
		t.Fatalf("not live: %v", got)
	}
	writeLive(t, p, "busy", "")
	if got := runs(); got["agent-done"] || !got["agent-open"] {
		t.Fatalf("live: %v, want only agent-open running", got)
	}
}
