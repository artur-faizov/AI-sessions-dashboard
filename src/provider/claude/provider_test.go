package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// --- fixture helpers ---

// claudeFixture creates a provider rooted at a temp dir; slug is one project
// slug dir, e.g. "-home-x-proj".
func claudeFixture(t *testing.T, slug string) (*Provider, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return &Provider{root: provider.NewRoot(root)}, dir
}

func writeLines(t *testing.T, path string, lines ...any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for _, l := range lines {
		switch v := l.(type) {
		case string:
			sb.WriteString(v)
		default:
			sb.WriteString(fmt.Sprint(v))
		}
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func userLine(uuid, ts, content string) string {
	return fmt.Sprintf(`{"type":"user","uuid":%q,"timestamp":%q,"cwd":"/home/x/proj","sessionId":"s1","message":{"role":"user","content":%s}}`,
		uuid, ts, mustJSON(content))
}

func userToolResultLine(uuid, ts, toolUseID, content string) string {
	return fmt.Sprintf(`{"type":"user","uuid":%q,"timestamp":%q,"cwd":"/home/x/proj","sessionId":"s1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":%s}]}}`,
		uuid, ts, toolUseID, mustJSON(content))
}

func userBlocksLine(uuid, ts, blocks string) string {
	return fmt.Sprintf(`{"type":"user","uuid":%q,"timestamp":%q,"cwd":"/home/x/proj","sessionId":"s1","message":{"role":"user","content":[%s]}}`,
		uuid, ts, blocks)
}

func assistantLine(uuid, ts, model string, in, out, cr, cw int64, blocks string) string {
	return fmt.Sprintf(`{"type":"assistant","uuid":%q,"timestamp":%q,"cwd":"/home/x/proj","sessionId":"s1","message":{"role":"assistant","model":%q,"content":[%s],"usage":{"input_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d,"output_tokens":%d}}}`,
		uuid, ts, model, blocks, in, cw, cr, out)
}

const textBlock = `{"type":"text","text":"hello there"}`

const imageBlock = `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aW1n"}}`

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func findNode(nodes []*provider.SessionNode, id string) *provider.SessionNode {
	for _, n := range nodes {
		if n.ID == id {
			return n
		}
		if found := findNode(n.Children, id); found != nil {
			return found
		}
	}
	return nil
}

// --- tests ---

func TestClaudeMalformedLineSkipped(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		"this is not json",
		userLine("u1", "2026-09-03T13:28:27.679Z", "fix the bug"),
		`{"type":"assistant","uuid":"a1","timestamp":"2026-09-03T13:28:28.000Z","cwd":"/home/x/proj","sessionId":"s1","message":{"role":"assistant","model":"m1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":5}}}`,
		`{"type":"unknown-thing","uuid":"z"}`,
	)
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	n := findNode(roots, "s1")
	if n == nil {
		t.Fatalf("session node missing: %s", jdump(roots))
	}
	if n.In != 10 || n.Out != 5 {
		t.Fatalf("totals in=%d out=%d, want 10/5", n.In, n.Out)
	}
}

func TestClaudeDedupAndZeroUsageExcluded(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	dup := assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, textBlock)
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.679Z", "hi"),
		dup,
		dup, // retry duplicate: same line uuid
		assistantLine("a2", "2026-09-03T13:28:29.000Z", "m1", 0, 0, 0, 0, textBlock),          // zero usage
		assistantLine("a3", "2026-09-03T13:28:30.000Z", "<synthetic>", 7, 0, 0, 0, textBlock), // synthetic
		assistantLine("a4", "2026-09-03T13:28:31.000Z", "m1", 100, 20, 30, 40, textBlock),
	)
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	n := findNode(roots, "s1")
	if n == nil {
		t.Fatal("session node missing")
	}
	if n.In != 110 || n.Out != 25 || n.Cr != 30 || n.Cw != 40 {
		t.Fatalf("totals in=%d out=%d cr=%d cw=%d", n.In, n.Out, n.Cr, n.Cw)
	}
	if n.MaxCtx != 170 {
		t.Fatalf("maxctx %d, want 170", n.MaxCtx)
	}
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0].Mid != "a1" || calls[1].Mid != "a4" {
		t.Fatalf("calls %s", jdump(calls))
	}
}

func TestClaudeSplitRequestKeepsFinalUsage(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	// One request streamed as three lines: early lines carry a partial
	// output count, the last one the final count.
	req := func(uuid, ts string, out int64) string {
		l := assistantLine(uuid, ts, "m1", 2, out, 100, 50, textBlock)
		return strings.Replace(l, `"type":"assistant",`, `"type":"assistant","requestId":"r1",`, 1)
	}
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.679Z", "hi"),
		req("a1", "2026-09-03T13:28:28.000Z", 8),
		req("a2", "2026-09-03T13:28:29.000Z", 8),
		req("a3", "2026-09-03T13:28:30.000Z", 3020),
	)
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	n := findNode(roots, "s1")
	if n == nil {
		t.Fatal("session node missing")
	}
	if n.In != 2 || n.Out != 3020 || n.Cr != 100 || n.Cw != 50 {
		t.Fatalf("totals in=%d out=%d cr=%d cw=%d, want 2/3020/100/50", n.In, n.Out, n.Cr, n.Cw)
	}
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].Mid != "a1" {
		t.Fatalf("calls %s", jdump(calls))
	}
}

func TestClaudeSubagentParenting(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "main.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.679Z", "explore the repo"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0,
			`{"type":"tool_use","id":"call_1","name":"Task","input":{"query":"x"}}`),
		assistantLine("a2", "2026-09-03T13:28:40.000Z", "m1", 20, 6, 0, 0, textBlock),
	)
	// subagent with matching meta toolUseId
	writeLines(t, filepath.Join(dir, "main", "subagents", "agent-matched.jsonl"),
		userLine("u9", "2026-09-03T13:28:29.000Z", "sub prompt"),
		assistantLine("a9", "2026-09-03T13:28:30.000Z", "m1", 50, 8, 0, 0, textBlock),
	)
	writeLines(t, filepath.Join(dir, "main", "subagents", "agent-matched.meta.json"),
		`{"agentType":"Explore","description":"find files","toolUseId":"call_1"}`)
	// subagent with no meta: filesystem fallback parent
	writeLines(t, filepath.Join(dir, "main", "subagents", "agent-fallback.jsonl"),
		assistantLine("a8", "2026-09-03T13:28:31.000Z", "m1", 7, 2, 0, 0, textBlock),
	)

	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	main := findNode(roots, "main")
	if main == nil {
		t.Fatal("main node missing")
	}
	if len(main.Children) != 2 {
		t.Fatalf("want 2 children, got %s", jdump(main.Children))
	}
	matched := findNode(roots, "agent-matched")
	if matched == nil {
		t.Fatal("matched subagent missing")
	}
	if matched.Parent != "main" || matched.Agent != "Explore" || matched.Source != "claude" {
		t.Fatalf("matched child wrong: %s", jdump(matched))
	}
	if matched.Title != "find files" {
		t.Fatalf("title %q, want meta description", matched.Title)
	}
	if matched.In != 50 || matched.Out != 8 {
		t.Fatalf("subagent totals %d/%d", matched.In, matched.Out)
	}
	fallback := findNode(roots, "agent-fallback")
	if fallback == nil || fallback.Parent != "main" {
		t.Fatalf("fallback child wrong: %s", jdump(fallback))
	}
	// subtree sums include children
	if main.Subtree.In != 10+20+50+7 {
		t.Fatalf("subtree in %d", main.Subtree.In)
	}
}

// nestedAgentsFixture is a session whose subagents launch subagents: main ->
// agent-a -> agent-b -> agent-d, plus agent-c and the fork agent-f under
// agent-a. All sit in main's one subagents/ dir. agent-a is found by its
// tool_use in main, agent-b by parentAgentId; agent-c, agent-d and agent-f
// (older meta without parentAgentId) by their tool_use in an agent transcript.
func nestedAgentsFixture(t *testing.T) *Provider {
	t.Helper()
	p, dir := claudeFixture(t, "-home-x-proj")
	launch := func(id string) string {
		return fmt.Sprintf(`{"type":"tool_use","id":%q,"name":"Agent","input":{}}`, id)
	}
	writeLines(t, filepath.Join(dir, "main.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.000Z", "plan the work"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, launch("call_a")),
	)
	sub := filepath.Join(dir, "main", "subagents")
	writeLines(t, filepath.Join(sub, "agent-a.jsonl"),
		userLine("u2", "2026-09-03T13:28:29.000Z", "step one"),
		assistantLine("a2", "2026-09-03T13:28:30.000Z", "m1", 20, 1, 0, 0, launch("call_b")),
		assistantLine("a3", "2026-09-03T13:28:31.000Z", "m1", 30, 1, 0, 0, launch("call_c")),
		assistantLine("a4", "2026-09-03T13:28:32.000Z", "m1", 40, 1, 0, 0, launch("call_f")),
	)
	writeLines(t, filepath.Join(sub, "agent-a.meta.json"),
		`{"agentType":"general-purpose","description":"step one","toolUseId":"call_a","spawnDepth":1}`)
	// parentAgentId names the launcher without the "agent-" file prefix
	writeLines(t, filepath.Join(sub, "agent-b.jsonl"),
		userLine("u3", "2026-09-03T13:28:33.000Z", "part b"),
		assistantLine("a5", "2026-09-03T13:28:34.000Z", "m1", 50, 1, 0, 0, launch("call_d")),
	)
	writeLines(t, filepath.Join(sub, "agent-b.meta.json"),
		`{"agentType":"general-purpose","description":"part b","toolUseId":"call_b","parentAgentId":"a","spawnDepth":2}`)
	writeLines(t, filepath.Join(sub, "agent-c.jsonl"),
		userLine("u4", "2026-09-03T13:28:35.000Z", "part c"),
		assistantLine("a6", "2026-09-03T13:28:36.000Z", "m1", 60, 1, 0, 0, textBlock),
	)
	writeLines(t, filepath.Join(sub, "agent-c.meta.json"),
		`{"agentType":"Explore","description":"part c","toolUseId":"call_c"}`)
	// third level, run in a subdir of the project
	writeLines(t, filepath.Join(sub, "agent-d.jsonl"),
		`{"type":"user","uuid":"u5","timestamp":"2026-09-03T13:28:37.000Z","cwd":"/home/x/proj/sub","message":{"role":"user","content":"part d"}}`,
		assistantLine("a7", "2026-09-03T13:28:38.000Z", "m1", 70, 1, 0, 0, textBlock),
	)
	writeLines(t, filepath.Join(sub, "agent-d.meta.json"),
		`{"agentType":"Explore","description":"part d","toolUseId":"call_d"}`)
	// a fork's transcript opens with a copy of the line that launched it
	writeLines(t, filepath.Join(sub, "agent-f.jsonl"),
		`{"type":"fork-context-ref"}`,
		assistantLine("a8", "2026-09-03T13:28:32.000Z", "m1", 0, 0, 0, 0, launch("call_f")),
		assistantLine("a9", "2026-09-03T13:28:39.000Z", "m1", 80, 1, 0, 0, textBlock),
	)
	writeLines(t, filepath.Join(sub, "agent-f.meta.json"),
		`{"agentType":"fork","isFork":true,"description":"forked","toolUseId":"call_f"}`)
	return p
}

func TestClaudeNestedSubagentParenting(t *testing.T) {
	p := nestedAgentsFixture(t)
	want := map[string]string{ // node -> its children
		"main":    "agent-a",
		"agent-a": "agent-b,agent-c,agent-f",
		"agent-b": "agent-d",
		"agent-c": "", "agent-d": "", "agent-f": "",
	}
	// map order varies between scans: an agent must nest whichever of it and
	// its launcher comes first
	for range 10 {
		roots, err := p.BuildTree(0)
		if err != nil {
			t.Fatal(err)
		}
		if len(roots) != 1 || roots[0].ID != "main" {
			t.Fatalf("want main as the only root, got %s", jdump(roots))
		}
		for id, w := range want {
			n := findNode(roots, id)
			if n == nil {
				t.Fatalf("%s missing: %s", id, jdump(roots))
			}
			var kids []string
			for _, k := range n.Children {
				if k.Parent != id {
					t.Fatalf("%s under %s has parent %v", k.ID, id, k.Parent)
				}
				kids = append(kids, k.ID)
			}
			slices.Sort(kids)
			if got := strings.Join(kids, ","); got != w {
				t.Fatalf("%s children %q, want %q", id, got, w)
			}
		}
		if d := findNode(roots, "agent-d"); d.Dir != "/home/x/proj" {
			t.Fatalf("third level must group with the session's project, dir %q", d.Dir)
		}
		// each level sums its own subtree once
		main, a, b := findNode(roots, "main"), findNode(roots, "agent-a"), findNode(roots, "agent-b")
		if main.Subtree.In != 10+90+50+60+70+80 || a.Subtree.In != 90+50+60+70+80 || b.Subtree.In != 50+70 {
			t.Fatalf("subtree in main=%d a=%d b=%d", main.Subtree.In, a.Subtree.In, b.Subtree.In)
		}
		if m := main.ByModel["m1"]; m == nil || m.In != main.Subtree.In {
			t.Fatalf("main bymodel %s, want in=%d", jdump(main.ByModel), main.Subtree.In)
		}
	}
}

func TestClaudeNestedSubagentSegments(t *testing.T) {
	p := nestedAgentsFixture(t)
	// each subagent span sits on its launcher's timeline, tied to the call
	// that launched it
	want := map[string]map[string]string{ // session -> subagent -> call mid
		"main":    {"agent-a": "a1"},
		"agent-a": {"agent-b": "a2", "agent-c": "a3", "agent-f": "a4"},
		"agent-b": {"agent-d": "a5"},
		"agent-d": {},
	}
	for sid, w := range want {
		segs, err := p.SessionSegments(sid)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, g := range segs {
			if g.Kind == provider.SegSub {
				got[g.Sub] = g.Mid
			}
		}
		if jdump(got) != jdump(w) {
			t.Fatalf("%s subagent spans %s, want %s", sid, jdump(got), jdump(w))
		}
	}
}

// A resumed session copies the history of the one it continues, so a launch
// line sits in both main transcripts: each agent stays under the session
// whose dir holds it, on every scan.
func TestClaudeSubagentParentResumedSession(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	launch := func(id string) string {
		return fmt.Sprintf(`{"type":"tool_use","id":%q,"name":"Agent","input":{}}`, id)
	}
	old := []any{
		userLine("u1", "2026-09-03T13:28:27.000Z", "plan the work"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, launch("call_old")),
	}
	writeLines(t, filepath.Join(dir, "first.jsonl"), old...)
	writeLines(t, filepath.Join(dir, "resumed.jsonl"), append(old,
		assistantLine("a2", "2026-09-03T14:00:00.000Z", "m1", 20, 5, 0, 0, launch("call_new")))...)
	for _, ag := range [][3]string{{"first", "old", "call_old"}, {"resumed", "new", "call_new"}} {
		sub := filepath.Join(dir, ag[0], "subagents")
		writeLines(t, filepath.Join(sub, "agent-"+ag[1]+".jsonl"),
			userLine("u"+ag[1], "2026-09-03T13:28:29.000Z", "sub"),
			assistantLine("a"+ag[1], "2026-09-03T13:28:30.000Z", "m1", 50, 8, 0, 0, textBlock),
		)
		writeLines(t, filepath.Join(sub, "agent-"+ag[1]+".meta.json"),
			fmt.Sprintf(`{"agentType":"Explore","toolUseId":%q}`, ag[2]))
	}
	for range 20 {
		roots, err := p.BuildTree(0)
		if err != nil {
			t.Fatal(err)
		}
		if n := findNode(roots, "agent-old"); n == nil || n.Parent != "first" {
			t.Fatalf("agent-old must stay under first: %s", jdump(n))
		}
		if n := findNode(roots, "agent-new"); n == nil || n.Parent != "resumed" {
			t.Fatalf("agent-new must stay under resumed: %s", jdump(n))
		}
		// both sessions start at the same copied line: their order must hold
		if len(roots) != 2 || roots[0].ID != "first" || roots[1].ID != "resumed" {
			t.Fatalf("root order must be stable: %s, %s", roots[0].ID, roots[1].ID)
		}
	}
}

// A session Claude Code continued under a new id ends on a continued-in line;
// the chain shows as one session under the latest id, with the subagents of
// both parts and the copied history counted once.
func TestClaudeContinuedSessionJoined(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	launch := func(id string) string {
		return fmt.Sprintf(`{"type":"tool_use","id":%q,"name":"Agent","input":{}}`, id)
	}
	old := []any{
		userLine("u1", "2026-09-03T13:28:27.000Z", "plan the work"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, launch("call_old")),
	}
	writeLines(t, filepath.Join(dir, "first.jsonl"), append(old,
		`{"type":"continued-in","timestamp":"2026-09-03T14:00:00.000Z","sessionId":"first","continuedInSessionId":"next"}`)...)
	writeLines(t, filepath.Join(dir, "next.jsonl"), append(old,
		assistantLine("a2", "2026-09-03T14:00:05.000Z", "m1", 20, 5, 0, 0, launch("call_new")))...)
	for _, ag := range [][3]string{{"first", "old", "call_old"}, {"next", "new", "call_new"}} {
		sub := filepath.Join(dir, ag[0], "subagents")
		writeLines(t, filepath.Join(sub, "agent-"+ag[1]+".jsonl"),
			userLine("u"+ag[1], "2026-09-03T13:28:29.000Z", "sub"),
			assistantLine("a"+ag[1], "2026-09-03T13:28:30.000Z", "m1", 50, 8, 0, 0, textBlock),
		)
		writeLines(t, filepath.Join(sub, "agent-"+ag[1]+".meta.json"),
			fmt.Sprintf(`{"agentType":"Explore","toolUseId":%q}`, ag[2]))
	}
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 || roots[0].ID != "next" {
		t.Fatalf("want next as the only root, got %s", jdump(roots))
	}
	r := roots[0]
	for _, id := range []string{"agent-old", "agent-new"} {
		if n := findNode(roots, id); n == nil || n.Parent != "next" {
			t.Fatalf("%s must sit under next: %s", id, jdump(n))
		}
	}
	if r.In != 10+20 || r.Subtree.In != 10+20+2*50 {
		t.Fatalf("copied history counted twice: in=%d subtree=%d", r.In, r.Subtree.In)
	}
	for _, sid := range []string{"next", "first"} { // the old id still resolves
		calls, err := p.SessionCalls(sid)
		if err != nil || len(calls) != 2 {
			t.Fatalf("%s calls %s, %v", sid, jdump(calls), err)
		}
	}
}

// A fork (--fork-session, bb "thread fork") copies the source's history into
// a new session with new uuids and a forkedFrom on each copied line; the copied
// calls count under the source only, unless the source is gone.
func TestClaudeForkCopiesCountedOnce(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	fork := func(l string) string {
		return strings.Replace(l, `"type":`, `"forkedFrom":{"sessionId":"src","messageUuid":"x"},"type":`, 1)
	}
	writeLines(t, filepath.Join(dir, "src.jsonl"),
		userLine("u1", "2026-09-03T13:00:00.000Z", "make hello.py"),
		assistantLine("a1", "2026-09-03T13:00:01.000Z", "m1", 10, 5, 0, 0, textBlock))
	writeLines(t, filepath.Join(dir, "fk.jsonl"),
		fork(userLine("c1", "2026-09-03T13:00:00.000Z", "make hello.py")),
		fork(assistantLine("c2", "2026-09-03T13:00:01.000Z", "m1", 10, 5, 0, 0, textBlock)),
		`{"type":"derived-from","v":1,"sessionId":"fk","sessions":[{"type":"claude_code_session","id":"src","via":"fork"}]}`,
		userLine("u2", "2026-09-03T14:00:00.000Z", "rename it"),
		assistantLine("a2", "2026-09-03T14:00:01.000Z", "m1", 20, 7, 0, 0, textBlock))
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	if n := findNode(roots, "fk"); n == nil || n.In != 20 || n.Out != 7 {
		t.Fatalf("fork must count only its own call: %s", jdump(n))
	}
	if n := findNode(roots, "src"); n == nil || n.In != 10 {
		t.Fatalf("source keeps its call: %s", jdump(n))
	}
	if txt, _ := p.SessionPrompt("fk"); len(txt) == 0 || txt[0] != "rename it" {
		t.Fatalf("fork prompt should be its own: %v", txt)
	}
	if err := os.Remove(filepath.Join(dir, "src.jsonl")); err != nil {
		t.Fatal(err)
	}
	roots, _ = p.BuildTree(0)
	if n := findNode(roots, "fk"); n == nil || n.In != 30 {
		t.Fatalf("with the source gone the copies count: %s", jdump(n))
	}
}

func TestClaudeSubagentParentLoop(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "main.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.000Z", "go"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, textBlock),
	)
	// corrupt meta: agent-x and agent-y name each other, agent-z itself
	for _, ag := range [][2]string{{"x", "y"}, {"y", "x"}, {"z", "z"}} {
		writeLines(t, filepath.Join(dir, "main", "subagents", "agent-"+ag[0]+".jsonl"),
			userLine("u"+ag[0], "2026-09-03T13:28:29.000Z", "sub"),
			assistantLine("a"+ag[0], "2026-09-03T13:28:30.000Z", "m1", 50, 8, 0, 0, textBlock),
		)
		writeLines(t, filepath.Join(dir, "main", "subagents", "agent-"+ag[0]+".meta.json"),
			fmt.Sprintf(`{"agentType":"Explore","parentAgentId":%q}`, ag[1]))
	}
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	main := findNode(roots, "main")
	if len(roots) != 1 || main == nil || main.Subtree.In != 10+3*50 {
		t.Fatalf("looping agents must stay under the session: %s", jdump(roots))
	}
	if z := findNode(roots, "agent-z"); z == nil || z.Parent != "main" {
		t.Fatalf("self-launched agent: %s", jdump(z))
	}
	for _, id := range []string{"agent-x", "agent-y", "agent-z"} {
		if _, err := p.SessionSegments(id); err != nil { // must return, not walk the loop forever
			t.Fatal(err)
		}
	}
}

func TestClaudeCallsHuFlag(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.679Z", "real question"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, textBlock),
		assistantLine("a0", "2026-09-03T13:28:28.500Z", "m1", 3, 1, 0, 0,
			`{"type":"tool_use","id":"call_1","name":"Read","input":{"path":"x"}}`),
		userToolResultLine("u2", "2026-09-03T13:28:29.000Z", "call_1", "file contents"),
		assistantLine("a2", "2026-09-03T13:28:30.000Z", "m1", 20, 6, 0, 0, textBlock),
	)
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 {
		t.Fatalf("want 3 calls, got %s", jdump(calls))
	}
	if calls[0].Hu != provider.TrigText {
		t.Fatal("first call follows real user text: hu must be text")
	}
	if calls[1].Hu != provider.TrigNone {
		t.Fatal("call after assistant: hu must be none")
	}
	if calls[2].Hu != provider.TrigNone {
		t.Fatal("call after tool_result user message: hu must be none")
	}
	if calls[0].Ctx != 10 {
		t.Fatalf("ctx %d", calls[0].Ctx)
	}
}

func TestClaudeCallsTriggerKinds(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.000Z", "typed message"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, textBlock),
		assistantLine("q1", "2026-09-03T13:28:29.000Z", "m1", 0, 0, 0, 0,
			`{"type":"tool_use","id":"call_q","name":"AskUserQuestion","input":{"question":"which?"}}`),
		userToolResultLine("u2", "2026-09-03T13:28:30.000Z", "call_q", "User answered: yes"),
		assistantLine("a2", "2026-09-03T13:28:31.000Z", "m1", 20, 6, 0, 0, textBlock),
		assistantLine("p1", "2026-09-03T13:28:32.000Z", "m1", 0, 0, 0, 0,
			`{"type":"tool_use","id":"call_p","name":"ExitPlanMode","input":{"plan":"do it"}}`),
		userToolResultLine("u3", "2026-09-03T13:28:33.000Z", "call_p", "plan approved"),
		assistantLine("a3", "2026-09-03T13:28:34.000Z", "m1", 15, 3, 0, 0, textBlock),
		assistantLine("b1", "2026-09-03T13:28:35.000Z", "m1", 0, 0, 0, 0,
			`{"type":"tool_use","id":"call_b","name":"Bash","input":{"command":"ls"}}`),
		userToolResultLine("u4", "2026-09-03T13:28:36.000Z", "call_b", "file list"),
		assistantLine("a4", "2026-09-03T13:28:37.000Z", "m1", 12, 2, 0, 0, textBlock),
		`{"type":"user","uuid":"u5","isMeta":true,"timestamp":"2026-09-03T13:28:38.000Z","message":{"role":"user","content":"meta noise"}}`,
		assistantLine("a5", "2026-09-03T13:28:39.000Z", "m1", 8, 1, 0, 0, textBlock),
		userBlocksLine("u6", "2026-09-03T13:28:40.000Z", imageBlock),
		assistantLine("a6", "2026-09-03T13:28:41.000Z", "m1", 9, 2, 0, 0, textBlock),
		userBlocksLine("u7", "2026-09-03T13:28:42.000Z", textBlock+","+imageBlock),
		assistantLine("a7", "2026-09-03T13:28:43.000Z", "m1", 7, 1, 0, 0, textBlock),
	)
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	wantMids := []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7"}
	if len(calls) != len(wantMids) {
		t.Fatalf("calls %s", jdump(calls))
	}
	wantHu := []provider.Trig{
		provider.TrigText,     // a1 after plain-string user text
		provider.TrigQuestion, // a2 after AskUserQuestion tool_result
		provider.TrigApproval, // a3 after ExitPlanMode tool_result
		provider.TrigNone,     // a4 after Bash tool_result
		provider.TrigNone,     // a5 after isMeta line
		provider.TrigImage,    // a6 after image-only content array
		provider.TrigNone,     // a7 after text+image array (has a human text block)
	}
	for i, c := range calls {
		if c.Mid != wantMids[i] {
			t.Fatalf("call %d mid %s, want %s", i, c.Mid, wantMids[i])
		}
		if c.Hu != wantHu[i] {
			t.Fatalf("call %s hu=%q, want %q", c.Mid, c.Hu, wantHu[i])
		}
		// the trigger case agrees with hu: a human answer (question,
		// approval) is "user", a plain tool result or an isMeta line is
		// "assistant"
		res, err := p.CallTrigger(c.Mid)
		if err != nil || res == nil {
			t.Fatalf("trigger %s: %v %v", c.Mid, res, err)
		}
		wantCase := "user"
		if c.Mid == "a4" || c.Mid == "a5" {
			wantCase = "assistant"
		}
		if res.Case != wantCase {
			t.Fatalf("call %s case=%q, want %q", c.Mid, res.Case, wantCase)
		}
		// only a1 asks: its AskUserQuestion block sits on a later, usage-less line
		if c.Ask != (c.Mid == "a1") {
			t.Fatalf("call %s ask=%v", c.Mid, c.Ask)
		}
	}
}

func TestClaudeCallsAskInText(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	q := `{"type":"text","text":"Done. Which ticket should I use?"}`
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.000Z", "start"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, q), // mid-turn: a tool follows
		assistantLine("t1", "2026-09-03T13:28:29.000Z", "m1", 0, 0, 0, 0,
			`{"type":"tool_use","id":"call_b","name":"Bash","input":{"command":"ls"}}`),
		userToolResultLine("u2", "2026-09-03T13:28:30.000Z", "call_b", "file list"),
		assistantLine("a2", "2026-09-03T13:28:31.000Z", "m1", 20, 6, 0, 0, textBlock),
		assistantLine("x2", "2026-09-03T13:28:32.000Z", "m1", 0, 0, 0, 0, q), // later line of a2's request
		userLine("u3", "2026-09-03T13:28:33.000Z", "PLN-1"),
		assistantLine("a3", "2026-09-03T13:28:34.000Z", "m1", 15, 3, 0, 0, textBlock), // turn end, no question
		userLine("u4", "2026-09-03T13:28:35.000Z", "thanks"),
		assistantLine("a4", "2026-09-03T13:28:36.000Z", "m1", 12, 2, 0, 0, q), // transcript end: still waiting
	)
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"a1": false, "a2": true, "a3": false, "a4": true}
	if len(calls) != len(want) {
		t.Fatalf("calls %s", jdump(calls))
	}
	for _, c := range calls {
		if c.Ask != want[c.Mid] {
			t.Fatalf("call %s ask=%v", c.Mid, c.Ask)
		}
	}
}

func TestClaudeTriggerCases(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, textBlock), // first line: start
		userLine("u2", "2026-09-03T13:28:29.000Z", "go fix it"),
		assistantLine("a2", "2026-09-03T13:28:30.000Z", "m1", 20, 6, 0, 0, textBlock), // prev: user
		assistantLine("a3", "2026-09-03T13:28:31.000Z", "m1", 15, 3, 0, 0,
			`{"type":"tool_use","id":"call_9","name":"Read","input":{"path":"a.go"}}`), // prev: assistant
		assistantLine("a4", "2026-09-03T13:28:32.000Z", "m1", 5, 1, 0, 0, textBlock),
	)

	res, err := p.CallTrigger("a1")
	if err != nil || res == nil {
		t.Fatalf("a1: %v %v", res, err)
	}
	if res.Case != "start" || res.Time != nil || len(res.Parts) != 0 {
		t.Fatalf("start case wrong: %s", jdump(res))
	}

	res, err = p.CallTrigger("a2")
	if err != nil || res == nil {
		t.Fatalf("a2: %v %v", res, err)
	}
	if res.Case != "user" || res.Time == nil {
		t.Fatalf("user case wrong: %s", jdump(res))
	}
	if len(res.Parts) != 1 {
		t.Fatalf("user parts: %s", jdump(res))
	}
	tp, ok := res.Parts[0].(provider.TriggerPartText)
	if !ok || tp.Text != "go fix it" || tp.Kind != "text" {
		t.Fatalf("user part wrong: %s", jdump(res.Parts))
	}

	res, err = p.CallTrigger("a4")
	if err != nil || res == nil {
		t.Fatalf("a4: %v %v", res, err)
	}
	if res.Case != "assistant" || len(res.Parts) != 1 {
		t.Fatalf("assistant case wrong: %s", jdump(res))
	}
	tp2, ok := res.Parts[0].(provider.TriggerPartTool)
	if !ok || tp2.Tool != "Read" || tp2.Input == "" || tp2.Output != "" {
		t.Fatalf("assistant tool part wrong: %s", jdump(res.Parts))
	}

	res, err = p.CallTrigger("nope")
	if err != nil || res != nil {
		t.Fatalf("not-found must return nil,nil, got %v %v", res, err)
	}
}

func TestClaudeTriggerSkipsSlashCommandExpansion(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.000Z",
			"<command-message>propose</command-message>\n<command-name>/propose</command-name>\n<command-args>add a topic</command-args>"),
		`{"type":"user","uuid":"u2","isMeta":true,"timestamp":"2026-09-03T13:28:27.500Z","message":{"role":"user","content":[{"type":"text","text":"skill body"}]}}`,
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, textBlock),
	)
	res, err := p.CallTrigger("a1")
	if err != nil || res == nil {
		t.Fatalf("a1: %v %v", res, err)
	}
	if res.Case != "user" || len(res.Parts) != 1 {
		t.Fatalf("trigger wrong: %s", jdump(res))
	}
	tp, ok := res.Parts[0].(provider.TriggerPartText)
	if !ok || tp.Text != "/propose add a topic" {
		t.Fatalf("part wrong: %s", jdump(res.Parts))
	}
}

func TestClaudeTriggerUserToolResultPart(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		assistantLine("a0", "2026-09-03T13:28:27.000Z", "m1", 9, 2, 0, 0,
			`{"type":"tool_use","id":"call_1","name":"Read","input":{"path":"x"}}`),
		userToolResultLine("u1", "2026-09-03T13:28:28.000Z", "call_1", "file contents here"),
		assistantLine("a1", "2026-09-03T13:28:29.000Z", "m1", 10, 5, 0, 0, textBlock),
	)
	res, err := p.CallTrigger("a1")
	if err != nil || res == nil {
		t.Fatalf("a1: %v %v", res, err)
	}
	// a user line holding only tool output is the AI's own continuation
	if res.Case != "assistant" || len(res.Parts) != 1 {
		t.Fatalf("tool_result trigger wrong: %s", jdump(res))
	}
	tp, ok := res.Parts[0].(provider.TriggerPartTool)
	if !ok || tp.Tool != "Read" || tp.Output != "file contents here" || tp.Input != "path: x" {
		t.Fatalf("tool part wrong: %s", jdump(res.Parts))
	}
}

func TestClaudePromptSkipsNoise(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.679Z", "<command-name>/model</command-name>"),
		userLine("u2", "2026-09-03T13:28:28.000Z", `<system-reminder>noise</system-reminder>`),
		`{"type":"user","uuid":"u3","isMeta":true,"timestamp":"2026-09-03T13:28:28.500Z","message":{"role":"user","content":"meta noise"}}`,
		userLine("u4", "2026-09-03T13:28:29.000Z", "real prompt here"),
		userToolResultLine("u5", "2026-09-03T13:28:30.000Z", "call_1", "res"),
		userLine("u6", "2026-09-03T13:28:31.000Z", "second real text"),
	)
	texts, err := p.SessionPrompt("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(texts) != 2 || texts[0] != "real prompt here" || texts[1] != "second real text" {
		t.Fatalf("prompt texts: %s", jdump(texts))
	}
}

func TestClaudeEmptySessionHidden(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"), "garbage line")
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	if findNode(roots, "s1") != nil {
		t.Fatal("session without a user request must be hidden")
	}
	calls, err := p.SessionCalls("s1")
	if err != nil || len(calls) != 0 {
		t.Fatalf("calls for empty session: %v %v", calls, err)
	}
}

func TestClaudeMtimeCacheRescan(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	path := filepath.Join(dir, "s1.jsonl")
	writeLines(t, path,
		userLine("u1", "2026-09-03T13:28:27.679Z", "hi"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, textBlock),
	)
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	if n := findNode(roots, "s1"); n == nil || n.In != 10 {
		t.Fatalf("first scan: %s", jdump(roots))
	}
	writeLines(t, path,
		userLine("u1", "2026-09-03T13:28:27.679Z", "hi"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, textBlock),
		assistantLine("a2", "2026-09-03T13:28:29.000Z", "m1", 500, 50, 0, 0, textBlock),
	)
	// ensure mtime differs from the cached value
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	roots, err = p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	n := findNode(roots, "s1")
	if n == nil || n.In != 510 {
		t.Fatalf("second scan must see updated data: %s", jdump(n))
	}
}

func TestClaudeSubagentCallsServed(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "main.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.679Z", "go"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0,
			`{"type":"tool_use","id":"call_1","name":"Task","input":{}}`),
	)
	writeLines(t, filepath.Join(dir, "main", "subagents", "agent-x.jsonl"),
		userLine("u9", "2026-09-03T13:28:29.000Z", "sub"),
		assistantLine("a9", "2026-09-03T13:28:30.000Z", "m1", 50, 8, 0, 0, textBlock),
	)
	writeLines(t, filepath.Join(dir, "main", "subagents", "agent-x.meta.json"),
		`{"agentType":"Explore","toolUseId":"call_1"}`)
	calls, err := p.SessionCalls("agent-x")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].Mid != "a9" || calls[0].Hu != provider.TrigText {
		t.Fatalf("subagent calls: %s", jdump(calls))
	}
	// trigger for a subagent mid must be found
	res, err := p.CallTrigger("a9")
	if err != nil || res == nil || res.Case != "user" {
		t.Fatalf("subagent trigger: %v %v", res, err)
	}
}

func TestClaudeSessionCallsNotFound(t *testing.T) {
	p, _ := claudeFixture(t, "-home-x-proj")
	if _, err := p.SessionCalls("nope"); err == nil {
		t.Fatal("unknown session must error")
	}
	if _, err := p.SessionPrompt("nope"); err == nil {
		t.Fatal("unknown session prompt must error")
	}
}

func TestClaudeActiveBeatsAndDur(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	now := time.Now().UnixMilli()
	ts := time.UnixMilli(now - 60_000).UTC().Format(time.RFC3339Nano)
	sent := time.UnixMilli(now - 90_000).UTC().Format(time.RFC3339Nano)
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", sent, "hi"),
		assistantLine("a1", ts, "m1", 10, 5, 0, 0, textBlock),
	)
	roots, err := p.BuildTree(now)
	if err != nil {
		t.Fatal(err)
	}
	n := findNode(roots, "s1")
	if n == nil {
		t.Fatal("node missing")
	}
	if !n.Active {
		t.Fatal("session updated 1min ago must be active")
	}
	// the beat runs from the prompt that sent the request to the reply
	if len(n.Beats) != 1 || n.Beats[0] != (provider.Beat{now - 90_000, now - 60_000}) {
		t.Fatalf("active session beats: %s", jdump(n.Beats))
	}
	if n.Dur <= 0 {
		t.Fatalf("dur %d", n.Dur)
	}
}

func jdump(o any) string {
	b, _ := json.Marshal(o)
	return string(b)
}

func TestClaudeProviderRootFromEnv(t *testing.T) {
	root := filepath.Join(t.TempDir(), "claude-projects")
	t.Setenv("CLAUDE_PROJECTS_DIR", root)
	p := New()
	if p.DataPath() != root {
		t.Fatalf("root %s, want %s", p.DataPath(), root)
	}
	if !p.FatalWhenMissing() {
		t.Fatal("claude must exit when its data dir is missing")
	}
	err := p.Available()
	if err == nil || !strings.Contains(err.Error(), root) {
		t.Fatalf("Available() must name %s, got %v", root, err)
	}
}

func TestClaudeProviderDefaultRoot(t *testing.T) {
	t.Setenv("CLAUDE_PROJECTS_DIR", "")
	p := New()
	if !strings.HasSuffix(p.DataPath(), filepath.Join(".claude", "projects")) {
		t.Fatalf("default root %s, want ~/.claude/projects", p.DataPath())
	}
}

func TestClaudeProviderAvailableOnExistingDir(t *testing.T) {
	t.Setenv("CLAUDE_PROJECTS_DIR", t.TempDir())
	if err := New().Available(); err != nil {
		t.Fatalf("existing dir must be available, got %v", err)
	}
}

func TestClaudeProviderPathSwitch(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CLAUDE_PROJECTS_DIR", root)
	p := New()
	if p.Name() != "claude" || !p.PathSwitchable() || p.DefaultPath() != root {
		t.Fatalf("name=%s switchable=%v default=%v", p.Name(), p.PathSwitchable(), p.DefaultPath())
	}
	bad := filepath.Join(root, "missing")
	if err := p.SetDataPath(bad); err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("a missing dir must be rejected naming it, got %v", err)
	}
	if p.DataPath() != root {
		t.Fatalf("data path changed to %s", p.DataPath())
	}
	other := t.TempDir()
	if err := p.SetDataPath(other); err != nil || p.DataPath() != other {
		t.Fatalf("switch: %v %s", err, p.DataPath())
	}
	if err := p.SetDataPath(""); err != nil || p.DataPath() != root {
		t.Fatalf("empty path must go back to the default: %v %s", err, p.DataPath())
	}
}

func TestPromptTitleFallback(t *testing.T) {
	f := &claudeFile{messages: []*claudeMsg{
		{role: "assistant"},
		{role: "user", human: "\n  first line  \nsecond"},
	}}
	if got := f.promptTitle(); got != "first line" {
		t.Fatalf("got %q", got)
	}
	f.messages[1].human = strings.Repeat("x", 100)
	if got := f.promptTitle(); got != strings.Repeat("x", claudeTitleMaxRunes)+"…" {
		t.Fatalf("not clipped: %q", got)
	}
	if got := (&claudeFile{}).promptTitle(); got != "" {
		t.Fatalf("want empty, got %q", got)
	}
}

func TestClaudeSlashCommandWithArgsIsPrompt(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.000Z", "<command-name>/model</command-name>\n<command-message>model</command-message>\n<command-args></command-args>"),
		userLine("u2", "2026-09-03T13:28:28.000Z", "<command-message>openspec-explore</command-message>\n<command-name>/openspec-explore</command-name>\n<command-args>revise the change</command-args>"),
		userLine("u3", "2026-09-03T13:28:29.000Z", "Another Claude session sent a message:\n<agent-message from=\"a1\">report</agent-message>"),
		userLine("u4", "2026-09-03T13:28:30.000Z", "<task-notification>\n<task-id>a1</task-id>\n</task-notification>"),
	)
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	n := findNode(roots, "s1")
	if n == nil {
		t.Fatal("session started by a slash command with args must be shown")
	}
	if n.Title != "/openspec-explore revise the change" {
		t.Fatalf("title %q", n.Title)
	}
	texts, _ := p.SessionPrompt("s1")
	if len(texts) != 1 {
		t.Fatalf("prompt texts: %s", jdump(texts))
	}
}

func TestClaudeAITitleKeepsSessionVisible(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		`{"type":"ai-title","aiTitle":"Named session"}`,
		userLine("u1", "2026-09-03T13:28:27.000Z", "<command-name>/clear</command-name>"),
	)
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	if n := findNode(roots, "s1"); n == nil || n.Title != "Named session" {
		t.Fatalf("ai-titled session: %s", jdump(n))
	}
}

func TestClaudeSubagentInheritsParentDir(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "main.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.000Z", "explore"),
	)
	writeLines(t, filepath.Join(dir, "main", "subagents", "agent-x.jsonl"),
		`{"type":"user","uuid":"u9","timestamp":"2026-09-03T13:28:29.000Z","cwd":"/home/x/proj/sub/dir","message":{"role":"user","content":"sub prompt"}}`,
	)
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	a := findNode(roots, "agent-x")
	if a == nil || a.Dir != "/home/x/proj" {
		t.Fatalf("subagent dir: %s", jdump(a))
	}
}

// Claude Code may hold a thread's user and assistant lines back and write
// them minutes later, while its "api-request" lines arrive as they happen:
// the requests after the last written line fill the chart as AI time until
// the held-back lines land.
func TestClaudePendingAPIRequestSegments(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	req := func(ts string) string {
		return fmt.Sprintf(`{"type":"api-request","sessionId":"s1","timestamp":%q,"querySource":"repl_main_thread"}`, ts)
	}
	path := filepath.Join(dir, "s1.jsonl")
	head := []any{
		userLine("u1", "2026-09-03T13:00:00.000Z", "go"),
		req("2026-09-03T13:00:00.500Z"),
		assistantLine("a1", "2026-09-03T13:00:05.000Z", "m1", 10, 5, 0, 0, textBlock),
	}
	pending := []any{req("2026-09-03T13:01:00.000Z"), req("2026-09-03T13:02:00.000Z"), req("2026-09-03T13:05:00.000Z")}
	writeLines(t, path, append(head, pending...)...)
	ms := func(ts string) int64 { return claudeParseMS(ts) }
	ai := func() [][2]int64 {
		segs, err := p.SessionSegments("s1")
		if err != nil {
			t.Fatal(err)
		}
		var out [][2]int64
		for _, g := range segs {
			if g.Kind == provider.SegAI {
				out = append(out, [2]int64{g.Start, g.End})
			}
		}
		return out
	}
	want := [][2]int64{
		{ms("2026-09-03T13:01:00.000Z"), ms("2026-09-03T13:02:00.000Z")},
		{ms("2026-09-03T13:02:00.000Z"), ms("2026-09-03T13:05:00.000Z")},
	}
	if got := ai(); jdump(got) != jdump(want) {
		t.Fatalf("pending spans %s, want %s", jdump(got), jdump(want))
	}
	time.Sleep(20 * time.Millisecond) // new mtime for the cache
	writeLines(t, path, append(append(head, pending...),
		assistantLine("a2", "2026-09-03T13:01:30.000Z", "m2", 10, 5, 0, 0, textBlock),
		assistantLine("a3", "2026-09-03T13:05:10.000Z", "m3", 10, 5, 0, 0, textBlock),
	)...)
	if got := ai(); len(got) != 0 {
		t.Fatalf("spans left after the lines were written: %s", jdump(got))
	}
}

// StartCtx is the ctx of the node's own first call, as /api/calls serves it,
// and never comes from a subagent.
func TestClaudeStartCtxMatchesFirstCall(t *testing.T) {
	p := nestedAgentsFixture(t)
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"main": 10, "agent-a": 20, "agent-b": 50, "agent-c": 60, "agent-d": 70, "agent-f": 80}
	var walk func(ns []*provider.SessionNode)
	seen := 0
	walk = func(ns []*provider.SessionNode) {
		for _, n := range ns {
			calls, err := p.SessionCalls(n.ID)
			if err != nil || len(calls) == 0 {
				t.Fatalf("calls of %s: %v %v", n.ID, calls, err)
			}
			if n.StartCtx != calls[0].Ctx || n.StartCtx != want[n.ID] {
				t.Fatalf("%s startctx %d, calls[0].ctx %d, want %d", n.ID, n.StartCtx, calls[0].Ctx, want[n.ID])
			}
			seen++
			walk(n.Children)
		}
	}
	walk(roots)
	if seen != len(want) {
		t.Fatalf("checked %d nodes, want %d", seen, len(want))
	}
}

// Newer transcripts record the thinking share of output_tokens; it is split
// out as reasoning (out keeps the rest), and older lines without it stay 0.
func TestClaudeThinkingTokensAsReasoning(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.679Z", "think hard"),
		`{"type":"assistant","uuid":"a1","timestamp":"2026-09-03T13:28:28.000Z","cwd":"/home/x/proj","sessionId":"s1","message":{"role":"assistant","model":"m1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":50,"output_tokens_details":{"thinking_tokens":42}}}}`,
		`{"type":"assistant","uuid":"a2","timestamp":"2026-09-03T13:28:29.000Z","cwd":"/home/x/proj","sessionId":"s1","message":{"role":"assistant","model":"m1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":5,"output_tokens":7}}}`,
		// a broken count larger than the output is capped at the output
		`{"type":"assistant","uuid":"a3","timestamp":"2026-09-03T13:28:30.000Z","cwd":"/home/x/proj","sessionId":"s1","message":{"role":"assistant","model":"m1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":5,"output_tokens":3,"output_tokens_details":{"thinking_tokens":9}}}}`,
	)
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]int64{{8, 42}, {7, 0}, {0, 3}}
	if len(calls) != len(want) {
		t.Fatalf("calls %s", jdump(calls))
	}
	for i, w := range want {
		if calls[i].Out != w[0] || calls[i].Reason != w[1] {
			t.Errorf("call %d out/reason = %d/%d, want %d/%d", i, calls[i].Out, calls[i].Reason, w[0], w[1])
		}
	}
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	n := findNode(roots, "s1")
	if n == nil || n.Out != 15 || n.Reason != 45 {
		t.Fatalf("node out/reason: %s", jdump(n))
	}
	if m := n.ByModel["m1"]; m == nil || m.Out != 15 || m.Reason != 45 {
		t.Fatalf("by model: %s", jdump(n.ByModel))
	}
}

// A call's hu reads the same line as its trigger case: isMeta lines written
// after a human input are skipped back to that input.
func TestClaudeHuSkipsMetaLikeTrigger(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	meta := func(uuid, ts string) string {
		return fmt.Sprintf(`{"type":"user","uuid":%q,"isMeta":true,"timestamp":%q,"message":{"role":"user","content":[{"type":"text","text":"expansion"}]}}`, uuid, ts)
	}
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.000Z",
			"<command-message>propose</command-message>\n<command-name>/propose</command-name>\n<command-args>add a topic</command-args>"),
		meta("m1", "2026-09-03T13:28:27.500Z"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, textBlock),
		assistantLine("q1", "2026-09-03T13:28:29.000Z", "m1", 0, 0, 0, 0,
			`{"type":"tool_use","id":"call_q","name":"AskUserQuestion","input":{"question":"which?"}}`),
		userToolResultLine("u2", "2026-09-03T13:28:30.000Z", "call_q", "User answered: yes"),
		meta("m2", "2026-09-03T13:28:30.500Z"),
		assistantLine("a2", "2026-09-03T13:28:31.000Z", "m1", 20, 6, 0, 0, textBlock),
		assistantLine("p1", "2026-09-03T13:28:32.000Z", "m1", 0, 0, 0, 0,
			`{"type":"tool_use","id":"call_p","name":"ExitPlanMode","input":{"plan":"do it"}}`),
		userToolResultLine("u3", "2026-09-03T13:28:33.000Z", "call_p", "plan approved"),
		meta("m3", "2026-09-03T13:28:33.500Z"),
		assistantLine("a3", "2026-09-03T13:28:34.000Z", "m1", 15, 3, 0, 0, textBlock),
	)
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]provider.Trig{"a1": provider.TrigText, "a2": provider.TrigQuestion, "a3": provider.TrigApproval}
	if len(calls) != len(want) {
		t.Fatalf("calls %s", jdump(calls))
	}
	for _, c := range calls {
		if c.Hu != want[c.Mid] {
			t.Fatalf("call %s hu=%q, want %q", c.Mid, c.Hu, want[c.Mid])
		}
		res, err := p.CallTrigger(c.Mid)
		if err != nil || res == nil || res.Case != "user" {
			t.Fatalf("call %s trigger: %s %v", c.Mid, jdump(res), err)
		}
	}
}

// A slash command typed without arguments whose expansion goes to the model
// (/commit, /review) is human input, like one with arguments.
func TestClaudeArglessSlashCommandIsHuman(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u0", "2026-09-03T13:28:26.000Z", "first prompt"),
		assistantLine("a0", "2026-09-03T13:28:26.500Z", "m1", 9, 2, 0, 0, textBlock),
		userLine("u1", "2026-09-03T13:28:27.000Z",
			"<command-message>commit</command-message>\n<command-name>/commit</command-name>\n<command-args></command-args>"),
		`{"type":"user","uuid":"m1","isMeta":true,"timestamp":"2026-09-03T13:28:27.500Z","message":{"role":"user","content":[{"type":"text","text":"commit body"}]}}`,
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0, textBlock),
	)
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[1].Mid != "a1" || calls[1].Hu != provider.TrigText {
		t.Fatalf("calls %s", jdump(calls))
	}
	res, err := p.CallTrigger("a1")
	if err != nil || res == nil || res.Case != "user" || len(res.Parts) != 1 {
		t.Fatalf("trigger: %s %v", jdump(res), err)
	}
	if tp, ok := res.Parts[0].(provider.TriggerPartText); !ok || tp.Text != "/commit" {
		t.Fatalf("part wrong: %s", jdump(res.Parts))
	}
	texts, _ := p.SessionPrompt("s1")
	if len(texts) != 2 || texts[1] != "/commit" {
		t.Fatalf("prompt texts: %s", jdump(texts))
	}
}

// A local command (/model) gets no model call: it stays noise and the next
// call is triggered by the prompt typed after it.
func TestClaudeLocalSlashCommandStaysNoise(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u0", "2026-09-03T13:28:26.000Z", "first prompt"),
		assistantLine("a0", "2026-09-03T13:28:26.500Z", "m1", 9, 2, 0, 0, textBlock),
		`{"type":"user","uuid":"c1","isMeta":true,"timestamp":"2026-09-03T13:28:27.000Z","message":{"role":"user","content":"<local-command-caveat>Caveat: local command</local-command-caveat>"}}`,
		userLine("u1", "2026-09-03T13:28:27.100Z",
			"<command-name>/model</command-name>\n<command-message>model</command-message>\n<command-args></command-args>"),
		userLine("u2", "2026-09-03T13:28:27.200Z", "<local-command-stdout>Set model to opus</local-command-stdout>"),
		userLine("u3", "2026-09-03T13:28:30.000Z", "next prompt"),
		assistantLine("a1", "2026-09-03T13:28:31.000Z", "m1", 10, 5, 0, 0, textBlock),
		userLine("u4", "2026-09-03T13:28:32.000Z", "<command-name>/clear</command-name>\n<command-args></command-args>"),
	)
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0].Hu != provider.TrigText || calls[1].Hu != provider.TrigText {
		t.Fatalf("calls %s", jdump(calls))
	}
	res, err := p.CallTrigger("a1")
	if err != nil || res == nil || res.Case != "user" || len(res.Parts) != 1 {
		t.Fatalf("trigger: %s %v", jdump(res), err)
	}
	if tp, ok := res.Parts[0].(provider.TriggerPartText); !ok || tp.Text != "next prompt" {
		t.Fatalf("part wrong: %s", jdump(res.Parts))
	}
	texts, _ := p.SessionPrompt("s1")
	if len(texts) != 2 || texts[0] != "first prompt" || texts[1] != "next prompt" {
		t.Fatalf("local commands must stay out of the prompt: %s", jdump(texts))
	}
}

// A tool result sharing its user line with a top-level image is human input
// (hu image, case user); with a text block it stays the AI's continuation.
func TestClaudeToolResultWithImageOrText(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	tr := func(id string) string {
		return fmt.Sprintf(`{"type":"tool_result","tool_use_id":%q,"content":"out"}`, id)
	}
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		userLine("u1", "2026-09-03T13:28:27.000Z", "start"),
		assistantLine("a1", "2026-09-03T13:28:28.000Z", "m1", 10, 5, 0, 0,
			`{"type":"tool_use","id":"call_1","name":"Bash","input":{"command":"ls"}}`),
		userBlocksLine("u2", "2026-09-03T13:28:29.000Z", tr("call_1")+","+imageBlock),
		assistantLine("a2", "2026-09-03T13:28:30.000Z", "m1", 20, 6, 0, 0,
			`{"type":"tool_use","id":"call_2","name":"Bash","input":{"command":"pwd"}}`),
		userBlocksLine("u3", "2026-09-03T13:28:31.000Z", tr("call_2")+","+textBlock),
		assistantLine("a3", "2026-09-03T13:28:32.000Z", "m1", 15, 3, 0, 0, textBlock),
	)
	calls, err := p.SessionCalls("s1")
	if err != nil || len(calls) != 3 {
		t.Fatalf("calls %s %v", jdump(calls), err)
	}
	want := map[string]struct {
		hu  provider.Trig
		cse string
	}{"a2": {provider.TrigImage, "user"}, "a3": {provider.TrigNone, "assistant"}}
	for _, c := range calls[1:] {
		w := want[c.Mid]
		res, err := p.CallTrigger(c.Mid)
		if err != nil || res == nil {
			t.Fatalf("trigger %s: %v %v", c.Mid, res, err)
		}
		if c.Hu != w.hu || res.Case != w.cse {
			t.Fatalf("call %s hu=%q case=%q, want %q %q", c.Mid, c.Hu, res.Case, w.hu, w.cse)
		}
	}
}

// Background-task notifications are written as user lines but come from the
// harness: they are not human input (no Hu, so no exchange split nor human
// wait), and the call they feed continues the AI's work (case "assistant").
// The origin field marks them; older transcripts only have the leading tag.
// A human message that merely quotes such a tag stays human.
func TestClaudeTaskNotificationIsNotHuman(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	notif := "<task-notification>\n<task-id>a0d9</task-id>\n<status>completed</status>\n<summary>Agent \"Step 1\" finished</summary>\n</task-notification>"
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		`{"type":"user","uuid":"u1","timestamp":"2026-09-03T10:00:00.000Z","cwd":"/home/x/proj","sessionId":"s1","origin":{"kind":"human"},"promptSource":"typed","message":{"role":"user","content":"run it in the background"}}`,
		reqLine("a1", "2026-09-03T10:00:05.000Z", "m1", 10, 5, 0, 0, textBlock),
		// current shape: origin task-notification, promptSource system
		`{"type":"user","uuid":"n1","timestamp":"2026-09-03T10:05:00.000Z","cwd":"/home/x/proj","sessionId":"s1","origin":{"kind":"task-notification","producer":"session-task"},"promptSource":"system","turnOrigin":"task_notification","message":{"role":"user","content":`+mustJSON(notif)+`}}`,
		reqLine("a2", "2026-09-03T10:05:04.000Z", "m1", 10, 5, 0, 0, textBlock),
		// the structural marker alone, whatever the content
		`{"type":"user","uuid":"n2","timestamp":"2026-09-03T10:06:00.000Z","cwd":"/home/x/proj","sessionId":"s1","origin":{"kind":"peer"},"message":{"role":"user","content":"Agent finished, see its report"}}`,
		reqLine("a3", "2026-09-03T10:06:04.000Z", "m1", 10, 5, 0, 0, textBlock),
		// a human quoting the tag mid-text
		`{"type":"user","uuid":"u2","timestamp":"2026-09-03T10:20:00.000Z","cwd":"/home/x/proj","sessionId":"s1","origin":{"kind":"human"},"message":{"role":"user","content":"why did the <task-notification> arrive twice?"}}`,
		reqLine("a4", "2026-09-03T10:20:05.000Z", "m1", 10, 5, 0, 0, textBlock),
		// older transcripts: no origin, the leading tag only
		userLine("n3", "2026-09-03T10:30:00.000Z", "  "+notif),
		reqLine("a5", "2026-09-03T10:30:03.000Z", "m1", 10, 5, 0, 0, textBlock),
	)
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		hu  provider.Trig
		cse string
	}{
		{provider.TrigText, "user"},
		{provider.TrigNone, "assistant"},
		{provider.TrigNone, "assistant"},
		{provider.TrigText, "user"},
		{provider.TrigNone, "assistant"},
	}
	if len(calls) != len(want) {
		t.Fatalf("calls %s", jdump(calls))
	}
	for i, c := range calls {
		res, err := p.CallTrigger(c.Mid)
		if err != nil || res == nil {
			t.Fatalf("trigger %s: %v %v", c.Mid, res, err)
		}
		if c.Hu != want[i].hu || res.Case != want[i].cse {
			t.Fatalf("call %s hu=%q case=%q, want %q %q", c.Mid, c.Hu, res.Case, want[i].hu, want[i].cse)
		}
	}
	// the notification is shown as what fed the call
	res, _ := p.CallTrigger(calls[1].Mid)
	if len(res.Parts) != 1 || !strings.Contains(jdump(res.Parts), "task-notification") {
		t.Fatalf("notification parts %s", jdump(res.Parts))
	}
	if prompts, _ := p.SessionPrompt("s1"); len(prompts) != 2 {
		t.Fatalf("prompts %q", prompts)
	}
	// only the wait for the human counts: 10:06:04..10:20:00 (not the gaps
	// before the notifications nor after a4)
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	n := findNode(roots, "s1")
	if n == nil || n.Wait != 13*60_000+56_000 {
		t.Fatalf("tree %s", jdump(roots))
	}
}

// Only known harness origins (and promptSource "system") mark a line as
// injected; an unknown origin kind falls back to the content rules, so new
// kinds of typed input stay human. A compaction summary is the harness's too:
// no human input, no pending wait.
func TestClaudeOriginKindsAndCompactSummary(t *testing.T) {
	p, dir := claudeFixture(t, "-home-x-proj")
	line := func(uuid, ts, extra, content string) string {
		return `{"type":"user","uuid":"` + uuid + `","timestamp":"` + ts + `","cwd":"/home/x/proj","sessionId":"s1"` + extra + `,"message":{"role":"user","content":` + mustJSON(content) + `}}`
	}
	summary := "This session is being continued from a previous conversation that ran out of context. The conversation is summarized below:\nAnalysis: ..."
	writeLines(t, filepath.Join(dir, "s1.jsonl"),
		line("u1", "2026-09-03T10:00:00.000Z", `,"origin":{"kind":"human"},"promptSource":"typed"`, "start"),
		reqLine("a1", "2026-09-03T10:00:05.000Z", "m1", 10, 5, 0, 0, textBlock),
		line("c1", "2026-09-03T10:01:00.000Z", `,"origin":{"kind":"coordinator"}`, "Please do step 2"),
		reqLine("a2", "2026-09-03T10:01:04.000Z", "m1", 10, 5, 0, 0, textBlock),
		line("k1", "2026-09-03T10:02:00.000Z", `,"origin":{"kind":"voice"}`, "hello there"),
		reqLine("a3", "2026-09-03T10:02:03.000Z", "m1", 10, 5, 0, 0, textBlock),
		line("k2", "2026-09-03T10:03:00.000Z", `,"origin":{"kind":"future-bot"}`, "<task-notification>\n<status>completed</status>\n</task-notification>"),
		reqLine("a4", "2026-09-03T10:03:03.000Z", "m1", 10, 5, 0, 0, textBlock),
		line("q1", "2026-09-03T10:04:00.000Z", `,"origin":{"kind":"human"},"promptSource":"queued"`, "and then this"),
		reqLine("a5", "2026-09-03T10:04:03.000Z", "m1", 10, 5, 0, 0, textBlock),
		line("s1", "2026-09-03T10:05:00.000Z", `,"promptSource":"sdk"`, "from the sdk"),
		reqLine("a6", "2026-09-03T10:05:03.000Z", "m1", 10, 5, 0, 0, textBlock),
		line("cs", "2026-09-03T10:10:00.000Z", `,"isCompactSummary":true,"isVisibleInTranscriptOnly":true`, summary),
		reqLine("a7", "2026-09-03T10:10:05.000Z", "m1", 10, 5, 0, 0, textBlock),
	)
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		hu  provider.Trig
		cse string
	}{
		{provider.TrigText, "user"},
		{provider.TrigNone, "assistant"}, // coordinator
		{provider.TrigText, "user"},      // unknown kind, plain text
		{provider.TrigNone, "assistant"}, // unknown kind, notification content
		{provider.TrigText, "user"},      // queued
		{provider.TrigText, "user"},      // sdk, no origin
		{provider.TrigNone, "assistant"}, // compaction summary
	}
	if len(calls) != len(want) {
		t.Fatalf("calls %s", jdump(calls))
	}
	for i, c := range calls {
		res, err := p.CallTrigger(c.Mid)
		if err != nil || res == nil {
			t.Fatalf("trigger %s: %v %v", c.Mid, res, err)
		}
		if c.Hu != want[i].hu || res.Case != want[i].cse {
			t.Fatalf("call %s hu=%q case=%q, want %q %q", c.Mid, c.Hu, res.Case, want[i].hu, want[i].cse)
		}
	}
	if prompts, _ := p.SessionPrompt("s1"); len(prompts) != 4 || strings.Contains(strings.Join(prompts, " "), "continued") {
		t.Fatalf("prompts %q", prompts)
	}

	// a summary written after the last call is no human input in flight
	writeLines(t, filepath.Join(dir, "s2.jsonl"),
		`{"type":"user","uuid":"v1","timestamp":"2026-09-03T10:00:00.000Z","cwd":"/home/x/proj","sessionId":"s2","message":{"role":"user","content":"start"}}`,
		reqLine("b1", "2026-09-03T10:00:05.000Z", "m1", 10, 5, 0, 0, textBlock),
		`{"type":"user","uuid":"v2","timestamp":"2026-09-03T10:30:00.000Z","cwd":"/home/x/proj","sessionId":"s2","isCompactSummary":true,"message":{"role":"user","content":`+mustJSON(summary)+`}}`,
	)
	roots, err := p.BuildTree(0)
	if err != nil {
		t.Fatal(err)
	}
	if n := findNode(roots, "s2"); n == nil || n.Wait != 0 {
		t.Fatalf("tree %s", jdump(roots))
	}
}
