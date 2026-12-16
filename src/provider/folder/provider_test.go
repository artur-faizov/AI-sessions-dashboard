package folder

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// src is a minimal in-memory source provider for export tests.
type src struct {
	provider.Provider // unused methods panic on purpose
}

func (src) Name() string { return "opencode" }
func (src) SessionCalls(sid string) ([]provider.CallRec, error) {
	return []provider.CallRec{{Mid: "m-" + sid, Time: 5, In: 10}}, nil
}
func (src) SessionPrompt(sid string) ([]string, error) { return []string{"hello " + sid}, nil }
func (src) CallTrigger(mid string) (*provider.TriggerResp, error) {
	return &provider.TriggerResp{Case: "text", Parts: []any{}}, nil
}

func tree() *provider.SessionNode {
	kid := &provider.SessionNode{ID: "kid", Parent: "root", Title: "child", Updated: 7, Children: []*provider.SessionNode{}, Source: "opencode"}
	return &provider.SessionNode{ID: "root", Title: "orig", Updated: 9, Children: []*provider.SessionNode{kid}, Source: "opencode"}
}

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	f, err := Collect(src{}, tree(), map[string]string{"root": "My name", "other": "x"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Names) != 1 || len(f.Sessions) != 2 || len(f.Triggers) != 2 {
		t.Fatalf("collect: names=%v sessions=%d triggers=%d", f.Names, len(f.Sessions), len(f.Triggers))
	}
	if _, err := Write(dir, f); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(dir, f); !errors.Is(err, ErrExists) {
		t.Fatalf("second write: want ErrExists, got %v", err)
	}

	p := New()
	if err := p.Available(); err == nil {
		t.Fatal("no folder selected must be unavailable")
	}
	if err := p.SetDataPath(filepath.Join(dir, "nope")); err == nil {
		t.Fatal("missing dir must be rejected")
	}
	if err := p.SetDataPath(dir); err != nil {
		t.Fatal(err)
	}
	nodes, err := p.BuildTree(0)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("tree: %v %v", nodes, err)
	}
	n := nodes[0]
	if n.Title != "My name" || n.Source != SourceName || n.Children[0].Source != SourceName {
		t.Fatalf("node: %+v", n)
	}
	calls, err := p.SessionCalls("kid")
	if err != nil || len(calls) != 1 || calls[0].Mid != "m-kid" {
		t.Fatalf("calls: %v %v", calls, err)
	}
	if pr, _ := p.SessionPrompt("root"); len(pr) != 1 || pr[0] != "hello root" {
		t.Fatalf("prompt: %v", pr)
	}
	if tr, _ := p.CallTrigger("m-root"); tr == nil || tr.Case != "text" {
		t.Fatalf("trigger: %v", tr)
	}
	if _, err := p.SessionCalls("missing"); err == nil {
		t.Fatal("unknown session must error")
	}
	if c := p.Candidates(); len(c) != 1 || c[0] != dir {
		t.Fatalf("candidates: %v", c)
	}
}

func TestIgnoresForeignFiles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"version":99}`), 0o644)
	os.WriteFile(filepath.Join(dir, "b.json"), []byte(`not json`), 0o644)
	os.WriteFile(filepath.Join(dir, "c.txt"), []byte(`x`), 0o644)
	p := New()
	if err := p.SetDataPath(dir); err != nil {
		t.Fatal(err)
	}
	nodes, err := p.BuildTree(0)
	if err != nil || len(nodes) != 0 {
		t.Fatalf("want empty tree, got %v %v", nodes, err)
	}
}

// batchSrc resolves triggers per session; the per-call lookup must stay unused.
type batchSrc struct{ src }

func (batchSrc) CallTrigger(string) (*provider.TriggerResp, error) { panic("per-call lookup used") }
func (batchSrc) SessionTriggers(sid string, calls []provider.CallRec) (map[string]*provider.TriggerResp, error) {
	out := map[string]*provider.TriggerResp{}
	for _, c := range calls {
		out[c.Mid] = &provider.TriggerResp{Case: "batch", Parts: []any{}}
	}
	return out, nil
}

func TestCollectUsesBatchTriggers(t *testing.T) {
	f, err := Collect(batchSrc{}, tree(), nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Triggers) != 2 || f.Triggers["m-root"].Case != "batch" {
		t.Fatalf("triggers: %v", f.Triggers)
	}
}

func TestSetDataPathEmptyStopsReadingAFolder(t *testing.T) {
	p := New()
	if err := p.SetDataPath(t.TempDir()); err != nil || p.Available() != nil {
		t.Fatalf("pick: %v", err)
	}
	if err := p.SetDataPath(""); err != nil || p.DataPath() != "" || p.Available() == nil || p.DefaultPath() != "" {
		t.Fatalf("empty path must clear the folder: %v %q", err, p.DataPath())
	}
}

// An export written before startctx existed gets it from its stored calls,
// so the tree matches calls[0].ctx of /api/calls.
func TestStartCtxFromExportedCalls(t *testing.T) {
	dir := t.TempDir()
	f := &File{Version: Version, Source: "opencode", Tree: tree(), Sessions: map[string]*SessionData{
		"root": {Calls: []provider.CallRec{{Mid: "a", Ctx: 300}, {Mid: "b", Ctx: 900}}},
		"kid":  {Calls: []provider.CallRec{{Mid: "c", Ctx: 40}}},
	}}
	if _, err := Write(dir, f); err != nil {
		t.Fatal(err)
	}
	p := New()
	if err := p.SetDataPath(dir); err != nil {
		t.Fatal(err)
	}
	nodes, err := p.BuildTree(0)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("tree: %v %v", nodes, err)
	}
	for _, n := range []*provider.SessionNode{nodes[0], nodes[0].Children[0]} {
		calls, _ := p.SessionCalls(n.ID)
		if n.StartCtx == 0 || n.StartCtx != calls[0].Ctx {
			t.Fatalf("%s startctx %d, calls %+v", n.ID, n.StartCtx, calls)
		}
	}
}

// A Claude export written before tool-result calls became "assistant" stored
// them as "user"; reading it relabels them, leaving human inputs alone.
func TestOldClaudeToolTriggersRelabeled(t *testing.T) {
	dir := t.TempDir()
	tool := map[string]any{"kind": "tool", "tool": "Bash", "input": "ls", "output": "x"}
	text := map[string]any{"kind": "text", "text": "go"}
	ask := map[string]any{"kind": "tool", "tool": "AskUserQuestion", "output": "yes"}
	f := &File{Version: Version, Source: "claude", Tree: tree(), Sessions: map[string]*SessionData{
		"root": {Calls: []provider.CallRec{{Mid: "a"}, {Mid: "b"}, {Mid: "c", Hu: provider.TrigQuestion}, {Mid: "d", Hu: provider.TrigImage}, {Mid: "f"}}},
		"kid":  {Calls: []provider.CallRec{{Mid: "e"}}},
	}, Triggers: map[string]*provider.TriggerResp{
		"a": {Case: "user", Parts: []any{text}},       // typed text
		"b": {Case: "user", Parts: []any{tool, tool}}, // tool output only
		"c": {Case: "user", Parts: []any{tool}},       // AskUserQuestion answer
		"d": {Case: "user", Parts: []any{tool}},       // tool output plus an image
		"e": {Case: "user", Parts: []any{tool}},       // subagent tool output
		"f": {Case: "user", Parts: []any{ask}},        // answer stored without hu (meta line after it)
	}}
	if _, err := Write(dir, f); err != nil {
		t.Fatal(err)
	}
	p := New()
	if err := p.SetDataPath(dir); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a": "user", "b": "assistant", "c": "user", "d": "user", "e": "assistant", "f": "user"}
	for mid, c := range want {
		res, err := p.CallTrigger(mid)
		if err != nil || res == nil || res.Case != c {
			t.Fatalf("%s: case %v, want %s (%v)", mid, res, c, err)
		}
	}
}

// Other sources keep their stored cases.
func TestToolTriggersKeptForOtherSources(t *testing.T) {
	dir := t.TempDir()
	f := &File{Version: Version, Source: "opencode", Tree: tree(), Sessions: map[string]*SessionData{
		"root": {Calls: []provider.CallRec{{Mid: "a"}}},
	}, Triggers: map[string]*provider.TriggerResp{
		"a": {Case: "user", Parts: []any{map[string]any{"kind": "tool", "tool": "Bash"}}},
	}}
	if _, err := Write(dir, f); err != nil {
		t.Fatal(err)
	}
	p := New()
	if err := p.SetDataPath(dir); err != nil {
		t.Fatal(err)
	}
	if res, _ := p.CallTrigger("a"); res == nil || res.Case != "user" {
		t.Fatalf("case %v", res)
	}
}

// fullSrc also tells segments and first-call context, like the Claude source.
type fullSrc struct{ src }

func (fullSrc) SessionSegments(sid string) ([]provider.Seg, error) {
	return []provider.Seg{{Kind: provider.SegSub, Start: 1, End: 4, Mid: "m-" + sid, Sub: "kid", Run: true}}, nil
}
func (fullSrc) CallContext(mid string) (*provider.ContextResp, error) {
	if mid != "m-root" {
		return nil, nil
	}
	return &provider.ContextResp{Mid: mid, Ctx: 10, Items: []provider.ContextItem{{Kind: "system", Tokens: 10, Est: "text"}}, Capturable: true}, nil
}

func TestRoundTripSegmentsAndContext(t *testing.T) {
	dir := t.TempDir()
	f, err := Collect(fullSrc{}, tree(), nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Contexts) != 1 || f.Contexts["m-root"].Capturable {
		t.Fatalf("contexts: %v", f.Contexts)
	}
	if _, err := Write(dir, f); err != nil {
		t.Fatal(err)
	}
	p := New()
	if err := p.SetDataPath(dir); err != nil {
		t.Fatal(err)
	}
	segs, err := p.SessionSegments("root")
	if err != nil || len(segs) != 1 || segs[0].Sub != "kid" || segs[0].Run {
		t.Fatalf("segs: %+v %v", segs, err)
	}
	c, err := p.CallContext("m-root")
	if err != nil || c == nil || c.Ctx != 10 || len(c.Items) != 1 {
		t.Fatalf("context: %+v %v", c, err)
	}
	if c, _ := p.CallContext("m-kid"); c != nil {
		t.Fatalf("no context stored for m-kid, got %+v", c)
	}
}

// Exports written before segs and contexts existed still load, without them.
func TestOldExportHasNoSegmentsOrContext(t *testing.T) {
	dir := t.TempDir()
	old := `{"version":1,"exportedAt":1,"source":"claude",
		"tree":{"id":"root","title":"t","updated":9,"children":[]},
		"sessions":{"root":{"prompt":["hi"],"calls":[{"mid":"m-root","time":5,"in":10}]}}}`
	if err := os.WriteFile(filepath.Join(dir, "root.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	p := New()
	p.SetDataPath(dir)
	if nodes, err := p.BuildTree(0); err != nil || len(nodes) != 1 {
		t.Fatalf("tree: %v %v", nodes, err)
	}
	if segs, err := p.SessionSegments("root"); err != nil || segs != nil {
		t.Fatalf("segs: %v %v", segs, err)
	}
	if c, err := p.CallContext("m-root"); err != nil || c != nil {
		t.Fatalf("context: %v %v", c, err)
	}
}
