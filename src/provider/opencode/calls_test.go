package opencode

import (
	"strings"
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
)

func TestSessionPromptExtractsRealUserTexts(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	long := strings.Repeat("x", 30000)
	msgs := []struct {
		mid  string
		tc   int64
		data string
	}{
		{"u1", 1000, `{"role":"user","time":{"created":1000}}`},
		{"a1", 2000, `{"role":"assistant","tokens":{"input":10,"output":5,"cache":{"read":0,"write":0},"reasoning":0}}`},
		{"u2", 3000, `{"role":"user","time":{"created":3000}}`},
	}
	for _, m := range msgs {
		if _, err := pool.Exec(`INSERT INTO message VALUES (?,?,?,?,?)`, m.mid, "s1", m.tc, m.tc, m.data); err != nil {
			t.Fatal(err)
		}
	}
	parts := []struct {
		pid, mid string
		tc       int64
		data     string
	}{
		{"p1", "u1", 1100, `{"type":"text","text":"fix the bug"}`},
		{"p2", "u1", 1200, `{"type":"text","synthetic":true,"text":"system note"}`},
		{"p3", "u1", 1300, `{"type":"text","text":"<system-reminder>noise</system-reminder>"}`},
		{"p4", "u1", 1400, `{"type":"text","text":"` + long + `"}`},
	}
	for _, p := range parts {
		if _, err := pool.Exec(`INSERT INTO part VALUES (?,?,?,?,?,?)`, p.pid, p.mid, "s1", p.tc, p.tc, p.data); err != nil {
			t.Fatal(err)
		}
	}
	p := activateDB(t, path)
	_, poolRO := p.poolFor()
	texts, err := sessionPrompt(poolRO, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(texts) != 2 || texts[0] != "fix the bug" {
		t.Fatalf("texts %v", texts)
	}
	if len(texts[1]) != 30000 {
		t.Fatalf("second text len %d", len(texts[1]))
	}
}

func TestSessionCallsTriggerKinds(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	msgs := []struct {
		mid  string
		tc   int64
		data string
	}{
		{"u1", 1000, `{"role":"user","time":{"created":1000}}`},
		{"a1", 2000, `{"role":"assistant","tokens":{"input":10,"output":5,"cache":{"read":0,"write":0},"reasoning":0}}`},
		{"q1", 3000, `{"role":"assistant"}`},
		{"a2", 4000, `{"role":"assistant","tokens":{"input":10,"output":5,"cache":{"read":0,"write":0},"reasoning":0}}`},
		{"q2", 5000, `{"role":"assistant"}`},
		{"a3", 6000, `{"role":"assistant","tokens":{"input":10,"output":5,"cache":{"read":0,"write":0},"reasoning":0}}`},
		{"u2", 7000, `{"role":"user","time":{"created":7000}}`},
		{"a4", 8000, `{"role":"assistant","tokens":{"input":10,"output":5,"cache":{"read":0,"write":0},"reasoning":0}}`},
	}
	for _, m := range msgs {
		if _, err := pool.Exec(`INSERT INTO message VALUES (?,?,?,?,?)`, m.mid, "s1", m.tc, m.tc, m.data); err != nil {
			t.Fatal(err)
		}
	}
	parts := []struct {
		pid, mid string
		tc       int64
		data     string
	}{
		{"p1", "u1", 1100, `{"type":"text","text":"hello"}`},
		{"p2", "q1", 3100, `{"type":"tool","tool":"question","state":{"status":"completed","input":{},"output":"User answered: yes"}}`},
		{"p3", "q2", 5100, `{"type":"tool","tool":"question","state":{"status":"error"}}`},
		{"p4", "u2", 7100, `{"type":"file","mime":"image/png","filename":"shot.png","url":"data:image/png;base64,AA=="}`},
	}
	for _, p := range parts {
		if _, err := pool.Exec(`INSERT INTO part VALUES (?,?,?,?,?,?)`, p.pid, p.mid, "s1", p.tc, p.tc, p.data); err != nil {
			t.Fatal(err)
		}
	}
	p := activateDB(t, path)
	_, poolRO := p.poolFor()
	calls, err := sessionCalls(poolRO, "s1")
	if err != nil {
		t.Fatal(err)
	}
	wantHu := []provider.Trig{provider.TrigText, provider.TrigQuestion, provider.TrigNone, provider.TrigImage}
	if len(calls) != len(wantHu) {
		t.Fatalf("calls %+v", calls)
	}
	for i, c := range calls {
		if c.Hu != wantHu[i] {
			t.Fatalf("call %s hu=%q, want %q", c.Mid, c.Hu, wantHu[i])
		}
	}
}

func TestSessionCallsAskFlag(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	tok := `"tokens":{"input":10,"output":5,"cache":{"read":0,"write":0},"reasoning":0}`
	for _, m := range []struct {
		mid  string
		tc   int64
		data string
	}{
		{"a1", 1000, `{"role":"assistant",` + tok + `}`},
		{"a2", 2000, `{"role":"assistant",` + tok + `}`},
		{"a3", 3000, `{"role":"assistant",` + tok + `}`},
	} {
		if _, err := pool.Exec(`INSERT INTO message VALUES (?,?,?,?,?)`, m.mid, "s1", m.tc, m.tc, m.data); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []struct {
		pid, mid string
		tc       int64
		data     string
	}{
		{"p1", "a1", 1100, `{"type":"tool","tool":"question","state":{"status":"running","input":{}}}`},
		{"p2", "a2", 2100, `{"type":"tool","tool":"bash","state":{"status":"completed"}}`},
		{"p3", "a3", 3100, `{"type":"tool","tool":"question","state":{"status":"completed","output":"yes"}}`},
	} {
		if _, err := pool.Exec(`INSERT INTO part VALUES (?,?,?,?,?,?)`, p.pid, p.mid, "s1", p.tc, p.tc, p.data); err != nil {
			t.Fatal(err)
		}
	}
	p := activateDB(t, path)
	_, poolRO := p.poolFor()
	calls, err := sessionCalls(poolRO, "s1")
	if err != nil {
		t.Fatal(err)
	}
	want := []bool{true, false, true}
	if len(calls) != len(want) {
		t.Fatalf("calls %+v", calls)
	}
	for i, c := range calls {
		if c.Ask != want[i] {
			t.Fatalf("call %s ask=%v, want %v", c.Mid, c.Ask, want[i])
		}
	}
}

func TestSessionCallsAskInText(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	tok := `"tokens":{"input":10,"output":5,"cache":{"read":0,"write":0},"reasoning":0}`
	for _, m := range []struct {
		mid  string
		tc   int64
		data string
	}{
		{"u1", 1000, `{"role":"user"}`},
		{"a1", 2000, `{"role":"assistant",` + tok + `}`}, // question mid-turn: a2 follows
		{"a2", 3000, `{"role":"assistant",` + tok + `}`}, // turn end with a question
		{"u2", 4000, `{"role":"user"}`},
		{"a3", 5000, `{"role":"assistant",` + tok + `}`}, // turn end, no question
		{"u3", 6000, `{"role":"user"}`},
		{"a4", 7000, `{"role":"assistant",` + tok + `}`}, // session end: still waiting
	} {
		if _, err := pool.Exec(`INSERT INTO message VALUES (?,?,?,?,?)`, m.mid, "s1", m.tc, m.tc, m.data); err != nil {
			t.Fatal(err)
		}
	}
	q := `{"type":"text","text":"Done. Which ticket should I use?"}`
	for _, p := range []struct {
		pid, mid string
		tc       int64
		data     string
	}{
		{"p1", "u1", 1100, `{"type":"text","text":"start"}`},
		{"p2", "a1", 2100, q},
		{"p3", "a2", 3100, `{"type":"text","text":"Plan ready. Which option?"}`},
		{"p4", "u2", 4100, `{"type":"text","text":"B"}`},
		{"p5", "a3", 5100, `{"type":"text","text":"Done."}`},
		{"p6", "u3", 6100, `{"type":"text","text":"thanks"}`},
		{"p7", "a4", 7100, q},
	} {
		if _, err := pool.Exec(`INSERT INTO part VALUES (?,?,?,?,?,?)`, p.pid, p.mid, "s1", p.tc, p.tc, p.data); err != nil {
			t.Fatal(err)
		}
	}
	p := activateDB(t, path)
	_, poolRO := p.poolFor()
	calls, err := sessionCalls(poolRO, "s1")
	if err != nil {
		t.Fatal(err)
	}
	want := []bool{false, true, false, true}
	if len(calls) != len(want) {
		t.Fatalf("calls %+v", calls)
	}
	for i, c := range calls {
		if c.Ask != want[i] {
			t.Fatalf("call %s ask=%v, want %v", c.Mid, c.Ask, want[i])
		}
	}
}

func TestCallTriggerCasesAndClipping(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	long := strings.Repeat("y", 70000)
	msgs := []struct {
		mid  string
		tc   int64
		data string
	}{
		{"u1", 1000, `{"role":"user","time":{"created":1000}}`},
		{"a1", 2000, `{"role":"assistant","tokens":{"input":10,"output":5,"cache":{"read":0,"write":0},"reasoning":0}}`},
		{"a2", 3000, `{"role":"assistant","tokens":{"input":10,"output":5,"cache":{"read":0,"write":0},"reasoning":0}}`},
	}
	for _, m := range msgs {
		if _, err := pool.Exec(`INSERT INTO message VALUES (?,?,?,?,?)`, m.mid, "s1", m.tc, m.tc, m.data); err != nil {
			t.Fatal(err)
		}
	}
	parts := []struct {
		pid, mid string
		tc       int64
		data     string
	}{
		{"p1", "u1", 1100, `{"type":"text","text":"` + long + `"}`},
		{"p2", "u1", 1200, `{"type":"text","text":"after the long part"}`},
		{"p3", "a1", 2100, `{"type":"text","text":"assistant reply"}`},
	}
	for _, p := range parts {
		if _, err := pool.Exec(`INSERT INTO part VALUES (?,?,?,?,?,?)`, p.pid, p.mid, "s1", p.tc, p.tc, p.data); err != nil {
			t.Fatal(err)
		}
	}
	p := activateDB(t, path)
	_, poolRO := p.poolFor()

	// a1 is preceded by the user message u1
	res, err := callTrigger(poolRO, "a1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Case != "user" {
		t.Fatalf("case %q", res.Case)
	}
	first := res.Parts[0].(provider.TriggerPartText)
	if !first.Cut || len([]rune(first.Text)) != provider.TriggerMax {
		t.Fatalf("long text not clipped: cut=%v len=%d", first.Cut, len(first.Text))
	}

	// a2 is preceded by another assistant message
	res, err = callTrigger(poolRO, "a2")
	if err != nil {
		t.Fatal(err)
	}
	if res.Case != "assistant" {
		t.Fatalf("case %q", res.Case)
	}

	// unknown message → nil (→ 404 at the API layer)
	res, err = callTrigger(poolRO, "nope")
	if err != nil || res != nil {
		t.Fatalf("want nil,nil; got %+v %v", res, err)
	}

	// a user message id → nil (not an assistant message)
	res, err = callTrigger(poolRO, "u1")
	if err != nil || res != nil {
		t.Fatalf("want nil,nil for user msg; got %+v %v", res, err)
	}
}

func TestCallTriggerStartCase(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	if _, err := pool.Exec(`INSERT INTO message VALUES (?,?,?,?,?)`, "a1", "s1", 100, 100,
		`{"role":"assistant","tokens":{"input":10,"output":5,"cache":{"read":0,"write":0},"reasoning":0}}`); err != nil {
		t.Fatal(err)
	}
	p := activateDB(t, path)
	_, poolRO := p.poolFor()
	res, err := callTrigger(poolRO, "a1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Case != "start" || res.Time != nil || len(res.Parts) != 0 {
		t.Fatalf("start case wrong: %+v", res)
	}
}

func TestCallTriggerNonStringRenderedAsIndentedJSON(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	if _, err := pool.Exec(`INSERT INTO message VALUES (?,?,?,?,?)`, "u1", "s1", 100, 100,
		`{"role":"user","time":{"created":100}}`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(`INSERT INTO message VALUES (?,?,?,?,?)`, "a1", "s1", 200, 200,
		`{"role":"assistant","tokens":{"input":10,"output":5,"cache":{"read":0,"write":0},"reasoning":0}}`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(`INSERT INTO part VALUES (?,?,?,?,?,?)`, "p1", "u1", "s1", 150, 150,
		`{"type":"tool","tool":"bash","state":{"status":"ok","input":{"cmd":"ls"},"output":"files"}}`); err != nil {
		t.Fatal(err)
	}
	p := activateDB(t, path)
	_, poolRO := p.poolFor()
	res, err := callTrigger(poolRO, "a1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Case != "user" {
		t.Fatalf("case %q", res.Case)
	}
	tool := res.Parts[0].(provider.TriggerPartTool)
	if tool.Kind != "tool" || tool.Tool != "bash" || tool.Status != "ok" {
		t.Fatalf("tool part wrong: %+v", tool)
	}
	if tool.Input != "{\n \"cmd\": \"ls\"\n}" {
		t.Fatalf("input not rendered as indented JSON: %q", tool.Input)
	}
	if tool.Output != "files" {
		t.Fatalf("string output kept raw: %q", tool.Output)
	}
	if tool.CutI || tool.CutO {
		t.Fatalf("unexpected cut flags: %+v", tool)
	}
}

func TestSessionSegmentsCarryToolInputAndOutput(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	if _, err := pool.Exec(`INSERT INTO part VALUES (?,?,?,?,?,?)`, "p1", "a1", "s1", 150, 150,
		`{"type":"tool","tool":"bash","state":{"status":"completed","input":{"command":"ls"},"output":"a\nb","time":{"start":100,"end":200}}}`); err != nil {
		t.Fatal(err)
	}
	p := activateDB(t, path)
	_, poolRO := p.poolFor()
	segs, err := sessionSegments(poolRO, "s1", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 1 || segs[0].Input != "ls" || segs[0].Output != "a\nb" {
		t.Fatalf("segs = %+v", segs)
	}
}

func TestCallSettledByCompletion(t *testing.T) {
	p := &Provider{}
	if !p.CallSettled(provider.CallRec{Mid: "a", End: 2000}) {
		t.Fatal("a call with a recorded completion must be settled")
	}
	if p.CallSettled(provider.CallRec{Mid: "a"}) {
		t.Fatal("a call without a completion may still be running")
	}
}

func TestSessionSegmentsRunningToolEndsNow(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	if _, err := pool.Exec(`INSERT INTO part VALUES (?,?,?,?,?,?)`, "p1", "a1", "s1", 150, 150,
		`{"type":"tool","tool":"bash","state":{"status":"running","input":{"command":"sleep 60"},"time":{"start":100}}}`); err != nil {
		t.Fatal(err)
	}
	p := activateDB(t, path)
	_, poolRO := p.poolFor()
	segs, err := sessionSegments(poolRO, "s1", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 1 || !segs[0].Run || segs[0].Start != 100 || segs[0].End != 1000 || segs[0].Input != "sleep 60" {
		t.Fatalf("segs = %+v", segs)
	}
}
