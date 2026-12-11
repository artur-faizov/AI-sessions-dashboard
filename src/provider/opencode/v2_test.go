package opencode

import (
	"database/sql"
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// schemaV2 is the subset of the opencode 2.x tables the provider reads.
const schemaV2 = `
CREATE TABLE session_v2 (
  id text PRIMARY KEY, project_id text NOT NULL, parent_id text, slug text NOT NULL,
  directory text NOT NULL, title text, version text NOT NULL,
  tokens_input integer DEFAULT 0 NOT NULL, tokens_output integer DEFAULT 0 NOT NULL,
  tokens_reasoning integer DEFAULT 0 NOT NULL, tokens_cache_read integer DEFAULT 0 NOT NULL,
  tokens_cache_write integer DEFAULT 0 NOT NULL, agent text, model text,
  time_created integer NOT NULL, time_updated integer NOT NULL, time_archived integer
);
CREATE TABLE session_message (
  id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL,
  time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL
);
CREATE TABLE session_part (
  message_id text NOT NULL, session_id text NOT NULL, ordinal integer NOT NULL,
  type text NOT NULL, call_id text, time_created integer NOT NULL, time_updated integer NOT NULL,
  data text NOT NULL, PRIMARY KEY (message_id, ordinal)
);
`

type v2fix struct {
	t    *testing.T
	pool *sql.DB
	seq  int
}

func (f *v2fix) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *v2fix) session(id, parent string, created, updated int64) {
	f.t.Helper()
	var par any
	if parent != "" {
		par = parent
	}
	f.exec(`INSERT INTO session_v2 (id, project_id, parent_id, slug, directory, title, version, tokens_input, agent, model, time_created, time_updated)
		VALUES (?, 'p', ?, ?, '/w', ?, '2.4.2', 100, 'build', '{"id":"m1","providerID":"gis"}', ?, ?)`,
		id, par, id, "title "+id, created, updated)
}

func (f *v2fix) msg(id, sid, typ string, at int64, data string) {
	f.t.Helper()
	f.seq++
	f.exec(`INSERT INTO session_message VALUES (?, ?, ?, ?, ?, ?, ?)`, id, sid, typ, f.seq, at, at, data)
}

func (f *v2fix) part(mid, sid string, ord int, typ string, at int64, data string) {
	f.t.Helper()
	f.exec(`INSERT INTO session_part VALUES (?, ?, ?, ?, NULL, ?, ?, ?)`, mid, sid, ord, typ, at, at, data)
}

// v2Fixture builds a v2 DB: session s1 (a user prompt with a skill, two
// assistant steps, a model switch, an idle marker, a second prompt answered
// with a question, and a subagent call) and its child session s2.
func v2Fixture(t *testing.T) (*Provider, *sql.DB) {
	t.Helper()
	path := tempDBPath(t)
	pool, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	f := &v2fix{t: t, pool: pool}
	f.exec(schemaV2)
	f.session("s1", "", 1000, 9000)
	f.session("s2", "s1", 5000, 5500)

	f.msg("u1", "s1", "user", 1000, `{"time":{"created":1000},"text":"fix it","files":[{"data":"","mime":"image/png","source":{"type":"inline"},"name":"a.png"}],"agents":[],"skills":[{"id":"x","name":"helper","text":"<skill_content>help</skill_content>"}]}`)
	f.msg("a1", "s1", "assistant", 1100, `{"time":{"created":1100,"completed":1500},"agent":"build","model":{"id":"m1","providerID":"gis"},"content":[],"finish":"tool-calls","tokens":{"input":800,"output":10,"reasoning":5,"cache":{"read":200,"write":0}}}`)
	f.part("a1", "s1", 0, "reasoning", 1200, `{"type":"reasoning","text":"think"}`)
	f.part("a1", "s1", 1, "tool", 1300, `{"type":"tool","id":"c1","name":"shell","state":{"status":"completed","input":{"command":"ls"},"content":[{"type":"text","text":"a\n"},{"type":"text","text":"Exit code: 0"}],"metadata":{}},"time":{"created":1300,"ran":1350,"completed":1450}}`)
	f.msg("ms", "s1", "model-switched", 1550, `{"time":{"created":1550},"model":{"id":"m2","providerID":"gis"}}`)
	// part_rows off: the parts are inline in the message
	f.msg("a2", "s1", "assistant", 1600, `{"time":{"created":1600,"completed":1900},"model":{"id":"m2","providerID":"gis"},"content":[{"type":"text","text":"Done."}],"finish":"stop","tokens":{"input":900,"output":20,"reasoning":0,"cache":{"read":200,"write":0}}}`)
	f.msg("i1", "s1", "idle", 1950, `{"time":{"created":1950},"outcome":"succeeded"}`)
	f.msg("u2", "s1", "user", 4000, `{"time":{"created":4000},"text":"more","files":[],"agents":[],"skills":[]}`)
	f.msg("a3", "s1", "assistant", 4100, `{"time":{"created":4100,"completed":4200},"model":{"id":"m2","providerID":"gis"},"content":[],"finish":"tool-calls","tokens":{"input":1000,"output":5,"reasoning":0,"cache":{"read":0,"write":0}}}`)
	f.part("a3", "s1", 0, "tool", 4150, `{"type":"tool","id":"c2","name":"question","state":{"status":"completed","input":{"q":"which?"},"content":[{"type":"text","text":"this one"}]},"time":{"created":4150,"ran":4150,"completed":4190}}`)
	f.part("a3", "s1", 1, "tool", 4195, `{"type":"tool","id":"c3","name":"subagent","state":{"status":"completed","input":{"agent":"explore","description":"look"},"content":[],"metadata":{"sessionID":"s2"}},"time":{"created":4195,"ran":4196,"completed":6000}}`)
	f.msg("i2", "s1", "idle", 9000, `{"time":{"created":9000},"outcome":"succeeded"}`)

	f.msg("u3", "s2", "synthetic", 5000, `{"time":{"created":5000},"text":"look around"}`)
	f.msg("a4", "s2", "assistant", 5100, `{"time":{"created":5100,"completed":5400},"model":{"id":"m1","providerID":"gis"},"content":[],"finish":"stop","tokens":{"input":300,"output":3,"reasoning":0,"cache":{"read":0,"write":0}}}`)
	return activateDB(t, path), pool
}

func TestV2ValidateDB(t *testing.T) {
	p, _ := v2Fixture(t)
	if ok, msg := validateDB(p.DataPath()); !ok {
		t.Fatalf("v2 db rejected: %s", msg)
	}
}

func TestV2Tree(t *testing.T) {
	p, _ := v2Fixture(t)
	roots := mustTree(t, p)
	if len(roots) != 1 || roots[0].ID != "s1" || len(roots[0].Children) != 1 || roots[0].Children[0].ID != "s2" {
		t.Fatalf("tree = %s", jdump(roots))
	}
	if roots[0].MaxCtx != 1100 || roots[0].Subtree.In != 200 {
		t.Fatalf("maxctx %d, subtree in %d", roots[0].MaxCtx, roots[0].Subtree.In)
	}
}

func TestV2Calls(t *testing.T) {
	p, _ := v2Fixture(t)
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 {
		t.Fatalf("calls = %s", jdump(calls))
	}
	want := []struct {
		mid   string
		hu    provider.Trig
		model string
		ctx   int64
	}{{"a1", provider.TrigText, "m1", 1000}, {"a2", "", "m2", 1100}, {"a3", provider.TrigText, "m2", 1000}}
	for i, w := range want {
		c := calls[i]
		if c.Mid != w.mid || c.Hu != w.hu || c.Model != w.model || c.Ctx != w.ctx {
			t.Fatalf("call %d = %+v, want %+v", i, c, w)
		}
	}
	if !calls[2].Ask {
		t.Fatal("the question tool call should ask")
	}
}

func TestV2Prompt(t *testing.T) {
	p, _ := v2Fixture(t)
	texts, err := p.SessionPrompt("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(texts) != 2 || texts[0] != "fix it" || texts[1] != "more" {
		t.Fatalf("prompt = %q", texts)
	}
}

func TestV2Segments(t *testing.T) {
	p, _ := v2Fixture(t)
	segs, err := p.SessionSegments("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 3 {
		t.Fatalf("segs = %s", jdump(segs))
	}
	sh, q, sa := segs[0], segs[1], segs[2]
	if sh.Kind != provider.SegTool || sh.Name != "shell" || sh.Start != 1350 || sh.End != 1450 || sh.Input != "ls" || sh.Output != "a\nExit code: 0" {
		t.Fatalf("shell seg = %+v", sh)
	}
	if q.Kind != provider.SegHuman {
		t.Fatalf("question seg = %+v", q)
	}
	if sa.Kind != provider.SegSub || sa.Sub != "s2" || sa.Name != "explore" {
		t.Fatalf("subagent seg = %+v", sa)
	}
}

func TestV2TriggerSkipsBookkeeping(t *testing.T) {
	p, _ := v2Fixture(t)
	// a2 follows a model switch; its trigger is the a1 step before it
	tr, err := p.CallTrigger("a2")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Case != "assistant" || len(tr.Parts) != 1 || len(tr.Reply) != 1 {
		t.Fatalf("trigger = %s", jdump(tr))
	}
	if tool, ok := tr.Parts[0].(provider.TriggerPartTool); !ok || tool.Tool != "shell" {
		t.Fatalf("trigger part = %s", jdump(tr.Parts[0]))
	}
	// a3 follows idle and a user message
	tr, err = p.CallTrigger("a3")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Case != "user" || len(tr.Parts) != 1 {
		t.Fatalf("trigger = %s", jdump(tr))
	}
	if tr, _ := p.CallTrigger("u1"); tr != nil {
		t.Fatalf("a user message has no trigger: %s", jdump(tr))
	}
}

func TestV2StateIdleAfterIdleMarker(t *testing.T) {
	_, pool := v2Fixture(t)
	// a3 ended in tool calls, but the idle marker after it ends the turn
	state, err := sessionState(pool, "s1", 9100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if state != provider.StateIdle {
		t.Fatalf("state = %q", state)
	}
}

func TestV2StateBusyOnRunningShell(t *testing.T) {
	p, pool := v2Fixture(t)
	f := &v2fix{t: t, pool: pool, seq: 100}
	f.msg("a5", "s2", "assistant", 5600, `{"time":{"created":5600},"model":{"id":"m1","providerID":"gis"},"content":[]}`)
	f.part("a5", "s2", 0, "tool", 5700, `{"type":"tool","id":"c9","name":"shell","state":{"status":"running","input":{"command":"sleep 9"}},"time":{"created":5700,"ran":5700}}`)
	_, ro := p.poolFor()
	// no process children are known: a running shell is busy, not waiting
	state, err := sessionState(ro, "s2", 9000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if state != provider.StateBusy {
		t.Fatalf("state = %q", state)
	}
}

// opencode 1.18 keeps writing the v1 tables into a database that already
// holds v2 rows from a 2.x preview; sessions of both layouts must be read.
func TestMixedV1V2Layouts(t *testing.T) {
	path := tempDBPath(t)
	pool, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	f := &v2fix{t: t, pool: pool}
	f.exec(schemaV2)
	f.exec(schema)
	f.session("s1", "", 1000, 9000)
	f.msg("u1", "s1", "user", 1000, `{"time":{"created":1000},"text":"old prompt"}`)
	f.msg("a1", "s1", "assistant", 1100, `{"time":{"created":1100,"completed":1500},"model":{"id":"m1","providerID":"gis"},"content":[{"type":"text","text":"Done."}],"finish":"stop","tokens":{"input":800,"output":10,"reasoning":5,"cache":{"read":200,"write":0}}}`)

	now := nowMS()
	seedSession(t, pool, "n1", now, nil, "/d", nil, 0)
	seedMsg(t, pool, "nu1", "n1", now-2000, "user", false)
	seedMsg(t, pool, "na1", "n1", now-1000, "assistant", true)

	p := activateDB(t, path)
	nodes := flatten(mustTree(t, p))
	if nodes["s1"] == nil || nodes["n1"] == nil {
		t.Fatalf("sessions of both layouts must show: %s", jdump(keys(nodes)))
	}
	if nodes["s1"].MaxCtx != 1000 || nodes["n1"].MaxCtx != 10 {
		t.Fatalf("maxctx v2 %d, v1 %d", nodes["s1"].MaxCtx, nodes["n1"].MaxCtx)
	}
	for sid, mid := range map[string]string{"s1": "a1", "n1": "na1"} {
		calls, err := p.SessionCalls(sid)
		if err != nil || len(calls) != 1 || calls[0].Mid != mid {
			t.Fatalf("calls of %s = %s, %v", sid, jdump(calls), err)
		}
		tr, err := p.CallTrigger(mid)
		if err != nil || tr == nil || tr.Case != "user" {
			t.Fatalf("trigger of %s = %s, %v", mid, jdump(tr), err)
		}
	}
	texts, err := p.SessionPrompt("s1")
	if err != nil || len(texts) != 1 || texts[0] != "old prompt" {
		t.Fatalf("v2 prompt = %q, %v", texts, err)
	}
}

func TestV2Context(t *testing.T) {
	p, _ := v2Fixture(t)
	cx, err := p.CallContext("a1")
	if err != nil || cx == nil {
		t.Fatalf("context = %v, %v", cx, err)
	}
	kinds := map[string]string{}
	for _, it := range cx.Items {
		kinds[it.Kind] = it.Label
	}
	if _, ok := kinds["user"]; !ok {
		t.Fatalf("no user item: %s", jdump(cx.Items))
	}
	if kinds["skills"] != "helper" {
		t.Fatalf("no skill item: %s", jdump(cx.Items))
	}
	if _, ok := kinds["files"]; !ok {
		t.Fatalf("no image item: %s", jdump(cx.Items))
	}
	if cx, _ := p.CallContext("a2"); cx != nil {
		t.Fatal("only the first call has a context")
	}
}

// StartCtx of every node is the ctx of its own first call as /api/calls
// serves it, for both the v2 and the v1 layout.
func TestTreeStartCtxMatchesFirstCall(t *testing.T) {
	p, _ := v2Fixture(t)
	nodes := flatten(mustTree(t, p))
	for _, id := range []string{"s1", "s2"} {
		n := nodes[id]
		if n == nil {
			t.Fatalf("missing %s: %s", id, jdump(keys(nodes)))
		}
		calls, err := p.SessionCalls(id)
		if err != nil || len(calls) == 0 {
			t.Fatalf("calls of %s: %v %v", id, calls, err)
		}
		if n.StartCtx != calls[0].Ctx || n.StartCtx == 0 {
			t.Fatalf("%s startctx %d, calls[0].ctx %d", id, n.StartCtx, calls[0].Ctx)
		}
	}
	if nodes["s1"].StartCtx == nodes["s1"].MaxCtx {
		t.Fatalf("s1 startctx %d should differ from maxctx", nodes["s1"].StartCtx)
	}

	pool, path := fixturePool(t)
	defer pool.Close()
	now := nowMS()
	seedSession(t, pool, "n1", now, nil, "/d", nil, 0)
	seedMsg(t, pool, "nu1", "n1", now-3000, "user", false)
	seedMsg(t, pool, "na1", "n1", now-2000, "assistant", true)
	seedMsg(t, pool, "na2", "n1", now-1000, "assistant", true)
	p1 := activateDB(t, path)
	n := flatten(mustTree(t, p1))["n1"]
	calls, err := p1.SessionCalls("n1")
	if err != nil || len(calls) == 0 || n == nil || n.StartCtx != calls[0].Ctx || n.StartCtx == 0 {
		t.Fatalf("v1 startctx: node %+v calls %+v err %v", n, calls, err)
	}
}

func TestSessionTriggersMatchCallTrigger(t *testing.T) {
	p, _ := v2Fixture(t)
	calls, err := p.SessionCalls("s1")
	if err != nil || len(calls) == 0 {
		t.Fatalf("calls = %s, %v", jdump(calls), err)
	}
	// u1 is a user message and a4 belongs to s2: both are left out
	ask := append(append([]provider.CallRec{}, calls...), provider.CallRec{Mid: "u1"}, provider.CallRec{Mid: "a4"})
	got, err := p.SessionTriggers("s1", ask)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(calls) {
		t.Fatalf("triggers for %d calls: %s", len(calls), jdump(got))
	}
	for _, c := range calls {
		want, err := p.CallTrigger(c.Mid)
		if err != nil {
			t.Fatal(err)
		}
		if jdump(got[c.Mid]) != jdump(want) {
			t.Fatalf("trigger of %s = %s, want %s", c.Mid, jdump(got[c.Mid]), jdump(want))
		}
	}
	if got, err := p.SessionTriggers("nope", calls); err != nil || len(got) != 0 {
		t.Fatalf("unknown session = %s, %v", jdump(got), err)
	}
}
