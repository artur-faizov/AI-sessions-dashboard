package dashboard

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// spans lists each turn as [first, last] call indexes.
func spans(ts []Turn) [][2]int {
	out := [][2]int{}
	for _, t := range ts {
		out = append(out, [2]int{t.First, t.Last})
	}
	return out
}

func TestBuildTurnsBoundaries(t *testing.T) {
	cases := []struct {
		name  string
		calls []provider.CallRec
		want  [][2]int
	}{
		{"empty", nil, [][2]int{}},
		{"single call", []provider.CallRec{{Mid: "a", Hu: provider.TrigText}}, [][2]int{{0, 0}}},
		{"single call not human", []provider.CallRec{{Mid: "a"}}, [][2]int{{0, 0}}},
		// a subagent: its first call is not human-triggered, it still opens the first exchange
		{"first not human", []provider.CallRec{{Mid: "a"}, {Mid: "b"}, {Mid: "c", Hu: provider.TrigText}, {Mid: "d"}},
			[][2]int{{0, 1}, {2, 3}}},
		// every trigger kind opens an exchange (an answered question too)
		{"kinds", []provider.CallRec{{Mid: "a", Hu: provider.TrigText}, {Mid: "b", Hu: provider.TrigQuestion},
			{Mid: "c", Hu: provider.TrigApproval}, {Mid: "d", Hu: provider.TrigImage}, {Mid: "e"}},
			[][2]int{{0, 0}, {1, 1}, {2, 2}, {3, 4}}},
	}
	for _, c := range cases {
		got := buildTurns(c.calls)
		if !reflect.DeepEqual(spans(got), c.want) {
			t.Errorf("%s: spans %v, want %v", c.name, spans(got), c.want)
		}
		for i, tu := range got {
			if tu.K != i+1 || tu.N != tu.Last-tu.First+1 ||
				tu.FirstMid != c.calls[tu.First].Mid || tu.LastMid != c.calls[tu.Last].Mid {
				t.Errorf("%s: turn %d = %+v", c.name, i, tu)
			}
		}
	}
}

func TestBuildTurnsFields(t *testing.T) {
	calls := []provider.CallRec{
		// Time is the finish time: start = 1000 - 200
		{Mid: "a", Time: 1000, Dur: 200, Ctx: 10, Hu: provider.TrigText},
		// asks the human in the middle of the exchange; the answer opens the next
		{Mid: "b", Time: 2000, Ctx: 20, Ask: true},
		{Mid: "c", Time: 3000, Ctx: 30},
		{Mid: "d", Time: 5000, Dur: 500, Ctx: 40, Hu: provider.TrigQuestion},
		// opencode-like: Time is the start, End the finish
		{Mid: "e", Time: 6000, End: 7500, Ctx: 50},
	}
	got := buildTurns(calls)
	want := []Turn{
		{K: 1, First: 0, Last: 2, FirstMid: "a", LastMid: "c", N: 3, Hu: provider.TrigText, Ask: true, Start: 800, Dur: 2200, CtxIn: 10, Ctx: 30},
		{K: 2, First: 3, Last: 4, FirstMid: "d", LastMid: "e", N: 2, Hu: provider.TrigQuestion, Start: 4500, Dur: 3000, CtxIn: 40, Ctx: 50},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("turns\n got %+v\nwant %+v", got, want)
	}
}

func TestBuildTurnsLiveLastCall(t *testing.T) {
	// the last call is still in flight: the exchange runs up to its Time so far
	calls := []provider.CallRec{
		{Mid: "a", Time: 1000, Dur: 100, Hu: provider.TrigText, Ctx: 5},
		{Mid: "b", Time: 4000, Ctx: 7},
	}
	got := buildTurns(calls)
	if len(got) != 1 || got[0].Dur != 3100 || got[0].CtxIn != 5 || got[0].Ctx != 7 || got[0].LastMid != "b" {
		t.Fatalf("turns %+v", got)
	}
	// a clock skew never yields a negative duration
	got = buildTurns([]provider.CallRec{{Mid: "a", Time: 1000}, {Mid: "b", Time: 10}})
	if got[0].Dur != 0 {
		t.Fatalf("dur %d", got[0].Dur)
	}
}

func TestTurnText(t *testing.T) {
	long := strings.Repeat("я", 400)
	cases := []struct {
		name  string
		parts []any
		want  string
	}{
		{"nil", nil, ""},
		{"text", []any{provider.TextPart("  hello\n\n  world  ")}, "hello world"},
		{"skips blank", []any{provider.TextPart(" \n"), provider.TextPart("second")}, "second"},
		{"tool output first", []any{provider.ToolPart("Bash", nil, "ls", "a.go")}, "a.go"},
		{"tool input", []any{provider.ToolPart("Bash", nil, "ls -la", nil)}, "ls -la"},
		{"tool name", []any{provider.ToolPart("AskUserQuestion", nil, nil, nil)}, "AskUserQuestion"},
		{"pointer", []any{&provider.TriggerPartText{Kind: "text", Text: "p"}}, "p"},
		// the folder provider decodes parts from JSON
		{"map text", []any{map[string]any{"kind": "text", "text": "from file"}}, "from file"},
		{"map tool", []any{map[string]any{"kind": "tool", "tool": "Read", "input": "x.go", "output": ""}}, "x.go"},
		{"unknown kind", []any{map[string]any{"kind": "image", "text": "no"}, provider.TextPart("yes")}, "yes"},
		{"cut", []any{provider.TextPart(long)}, strings.Repeat("я", turnTextMax)},
	}
	for _, c := range cases {
		if got := turnText(c.parts); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// countingProvider counts CallTrigger lookups per mid; a lookup of a mid
// in fail errors, and hook (when set) runs at the start of every lookup.
type countingProvider struct {
	*fakeProvider
	mu   sync.Mutex
	n    map[string]int
	fail map[string]bool
	hook func(mid string)
}

func (c *countingProvider) CallTrigger(mid string) (*provider.TriggerResp, error) {
	c.mu.Lock()
	c.n[mid]++
	hook, fail := c.hook, c.fail[mid]
	c.mu.Unlock()
	if hook != nil {
		hook(mid)
	}
	if fail {
		return nil, errors.New("lookup failed")
	}
	c.fakeProvider.mu.Lock()
	defer c.fakeProvider.mu.Unlock()
	return c.triggers[mid], nil
}

func (c *countingProvider) setReply(mid, text string) {
	c.fakeProvider.mu.Lock()
	defer c.fakeProvider.mu.Unlock()
	c.triggers[mid].Reply = []any{provider.TextPart(text)}
}

func (c *countingProvider) count(mid string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[mid]
}

// batchProvider resolves triggers only through SessionTriggers.
type batchProvider struct {
	*fakeProvider
	asked [][]string
}

func (b *batchProvider) CallTrigger(string) (*provider.TriggerResp, error) {
	panic("per-call lookup used")
}

func (b *batchProvider) SessionTriggers(sid string, calls []provider.CallRec) (map[string]*provider.TriggerResp, error) {
	var mids []string
	out := map[string]*provider.TriggerResp{}
	for _, c := range calls {
		mids = append(mids, c.Mid)
		if t := b.triggers[c.Mid]; t != nil {
			out[c.Mid] = t
		}
	}
	b.asked = append(b.asked, mids)
	return out, nil
}

// settledProvider marks its calls finished by their End (opencode-like):
// a settled call's texts are final even when it is the session's last.
type settledProvider struct{ *countingProvider }

func (s *settledProvider) CallSettled(c provider.CallRec) bool { return c.End > 0 }

func turnsSession() *fakeProvider {
	p := newLenient("alpha", "/data/alpha.db")
	p.calls = map[string][]provider.CallRec{"s1": {
		{Mid: "m1", Time: 1000, Dur: 100, Ctx: 100, Hu: provider.TrigText},
		{Mid: "m2", Time: 2000, Ctx: 200, Ask: true},
		{Mid: "m3", Time: 3000, Ctx: 300, Hu: provider.TrigQuestion},
		{Mid: "m4", Time: 4000, Ctx: 400},
	}}
	p.triggers = map[string]*provider.TriggerResp{
		"m1": {Case: "user", Parts: []any{provider.TextPart("fix   the\nbug")}, Reply: []any{provider.TextPart("looking")}},
		"m2": {Case: "assistant", Parts: []any{provider.ToolPart("Read", nil, "a.go", "code")},
			Reply: []any{provider.ToolPart("AskUserQuestion", nil, "which one?", nil)}},
		"m3": {Case: "user", Parts: []any{provider.ToolPart("AskUserQuestion", nil, "which one?", "the first")}},
		"m4": {Case: "assistant", Reply: []any{provider.TextPart("working")}},
	}
	return p
}

func getTurns(t *testing.T, url string) []map[string]any {
	t.Helper()
	status, body := httpGet(t, url)
	if status != 200 {
		t.Fatalf("status %d body %v", status, body)
	}
	list, ok := body["turns"].([]any)
	if !ok {
		t.Fatalf("no turns: %v", body)
	}
	out := make([]map[string]any, len(list))
	for i, x := range list {
		out[i] = x.(map[string]any)
	}
	return out
}

func TestAPITurns(t *testing.T) {
	p := &countingProvider{fakeProvider: turnsSession(), n: map[string]int{}}
	srv := apiServerWith(t, []provider.Provider{p})

	ts := getTurns(t, srv.URL+"/api/turns/alpha:s1")
	if len(ts) != 2 {
		t.Fatalf("turns %v", ts)
	}
	a, b := ts[0], ts[1]
	if a["k"].(float64) != 1 || a["first"].(float64) != 0 || a["last"].(float64) != 1 || a["n"].(float64) != 2 ||
		a["first_mid"] != "alpha:m1" || a["last_mid"] != "alpha:m2" || a["hu"] != "text" || a["ask"] != true ||
		a["start"].(float64) != 900 || a["dur"].(float64) != 1100 || a["ctx_in"].(float64) != 100 || a["ctx"].(float64) != 200 ||
		a["you"] != "fix the bug" || a["ai"] != "which one?" {
		t.Fatalf("turn 1 %v", a)
	}
	if b["first_mid"] != "alpha:m3" || b["last_mid"] != "alpha:m4" || b["hu"] != "question" || b["ask"] != nil ||
		b["you"] != "the first" || b["ai"] != "working" || b["ctx_in"].(float64) != 300 || b["ctx"].(float64) != 400 {
		t.Fatalf("turn 2 %v", b)
	}

	// finished calls are read once; the live last call on every request
	p.setReply("m4", "done now")
	ts = getTurns(t, srv.URL+"/api/turns/alpha:s1")
	if ts[1]["ai"] != "done now" {
		t.Fatalf("live reply not re-read: %v", ts[1])
	}
	for _, mid := range []string{"m1", "m2", "m3"} {
		if n := p.count(mid); n != 1 {
			t.Fatalf("%s looked up %d times", mid, n)
		}
	}
	if n := p.count("m4"); n != 2 {
		t.Fatalf("live m4 looked up %d times", n)
	}

	// the session goes on: m4 is finished now and gets cached
	p.fakeProvider.mu.Lock()
	p.calls["s1"] = append(p.calls["s1"], provider.CallRec{Mid: "m5", Time: 6000, Ctx: 500, Hu: provider.TrigText})
	p.triggers["m5"] = &provider.TriggerResp{Case: "user", Parts: []any{provider.TextPart("next")}}
	p.fakeProvider.mu.Unlock()
	ts = getTurns(t, srv.URL+"/api/turns/alpha:s1")
	getTurns(t, srv.URL+"/api/turns/alpha:s1")
	if len(ts) != 3 || ts[2]["you"] != "next" || ts[2]["ai"] != "" || ts[1]["ai"] != "done now" {
		t.Fatalf("turns %v", ts)
	}
	if n := p.count("m4"); n != 3 {
		t.Fatalf("finished m4 looked up %d times", n)
	}
}

func TestAPITurnsBatch(t *testing.T) {
	p := &batchProvider{fakeProvider: turnsSession()}
	srv := apiServerWith(t, []provider.Provider{p})
	ts := getTurns(t, srv.URL+"/api/turns/alpha:s1")
	if len(ts) != 2 || ts[0]["you"] != "fix the bug" || ts[1]["ai"] != "working" {
		t.Fatalf("turns %v", ts)
	}
	getTurns(t, srv.URL+"/api/turns/alpha:s1")
	want := [][]string{{"m1", "m2", "m3", "m4"}, {"m4"}}
	if !reflect.DeepEqual(p.asked, want) {
		t.Fatalf("batches %v, want %v", p.asked, want)
	}
}

func TestAPITurnsEdges(t *testing.T) {
	p := turnsSession()
	p.calls["empty"] = []provider.CallRec{}
	// a single call whose trigger is unknown: no texts, still an exchange
	p.calls["one"] = []provider.CallRec{{Mid: "x", Time: 50, Ctx: 9}}
	srv := serveOne(t, p)

	_, raw := httpGetRaw(t, srv.URL+"/api/turns/alpha:empty")
	if strings.TrimSpace(raw) != `{"turns":[]}` {
		t.Fatalf("empty session: %s", raw)
	}
	ts := getTurns(t, srv.URL+"/api/turns/alpha:one")
	if len(ts) != 1 || ts[0]["hu"] != "" || ts[0]["you"] != "" || ts[0]["ai"] != "" || ts[0]["n"].(float64) != 1 {
		t.Fatalf("single call %v", ts)
	}

	// the same error conventions as /api/calls
	if status, body := httpGet(t, srv.URL+"/api/turns/alpha:nope"); status != 500 || body["error"] == nil {
		t.Fatalf("unknown session: status %d body %v", status, body)
	}
	if status, _ := httpGet(t, srv.URL+"/api/turns/beta:s1"); status != 404 {
		t.Fatalf("unknown provider: status %d", status)
	}
}

func TestAPITurnsFailedLookupSkipped(t *testing.T) {
	p := &countingProvider{fakeProvider: turnsSession(), n: map[string]int{}, fail: map[string]bool{"m2": true}}
	srv := apiServerWith(t, []provider.Provider{p})
	for i := 1; i <= 2; i++ {
		ts := getTurns(t, srv.URL+"/api/turns/alpha:s1")
		// m2's lookup fails: only its text is empty, the rest of the table stands
		if len(ts) != 2 || ts[0]["you"] != "fix the bug" || ts[0]["ai"] != "" || ts[1]["you"] != "the first" {
			t.Fatalf("request %d: turns %v", i, ts)
		}
		// a failed lookup is not cached: it is retried on the next request
		if n := p.count("m2"); n != i {
			t.Fatalf("request %d: m2 looked up %d times", i, n)
		}
	}
	if n := p.count("m1"); n != 1 {
		t.Fatalf("m1 looked up %d times", n)
	}
}

func TestAPITurnsMissingTriggerNotCached(t *testing.T) {
	p := &countingProvider{fakeProvider: turnsSession(), n: map[string]int{}}
	delete(p.triggers, "m3") // not found yet (e.g. not written to disk)
	srv := apiServerWith(t, []provider.Provider{p})
	ts := getTurns(t, srv.URL+"/api/turns/alpha:s1")
	if ts[1]["you"] != "" {
		t.Fatalf("turns %v", ts)
	}
	p.fakeProvider.mu.Lock()
	p.triggers["m3"] = &provider.TriggerResp{Case: "user", Parts: []any{provider.TextPart("found later")}}
	p.fakeProvider.mu.Unlock()
	ts = getTurns(t, srv.URL+"/api/turns/alpha:s1")
	if ts[1]["you"] != "found later" {
		t.Fatalf("missing trigger was cached: %v", ts)
	}
	getTurns(t, srv.URL+"/api/turns/alpha:s1")
	if n := p.count("m3"); n != 2 {
		t.Fatalf("m3 looked up %d times, want 2 (cached once found)", n)
	}
}

func TestTurnsCachedAsRead(t *testing.T) {
	p := &countingProvider{fakeProvider: turnsSession(), n: map[string]int{}}
	s := newServer(false, []provider.Provider{p})
	var cachedEarly bool
	p.hook = func(mid string) {
		if mid == "m3" {
			// m1 and m2 are read before m3: their texts are cached already
			_, you := s.turnTexts.get(turnKey("you", "alpha", "/data/alpha.db", "m1"))
			_, ai := s.turnTexts.get(turnKey("ai", "alpha", "/data/alpha.db", "m2"))
			cachedEarly = you && ai
		}
	}
	if _, err := s.turns(p, "s1"); err != nil {
		t.Fatal(err)
	}
	if !cachedEarly {
		t.Fatal("texts are cached only after the whole request")
	}
}

func TestTurnsConcurrentShareOneComputation(t *testing.T) {
	p := &countingProvider{fakeProvider: turnsSession(), n: map[string]int{}}
	s := newServer(false, []provider.Provider{p})
	started, release := make(chan struct{}), make(chan struct{})
	p.hook = func(mid string) {
		if mid == "m1" {
			close(started)
			<-release
		}
	}
	type res struct {
		turns []Turn
		err   error
	}
	out := make(chan res, 2)
	run := func() {
		ts, err := s.turns(p, "s1")
		out <- res{ts, err}
	}
	go run()
	<-started
	go run()
	// wait until the second request has joined the first one's computation
	for deadline := time.Now().Add(5 * time.Second); ; {
		s.turnFlights.mu.Lock()
		f := s.turnFlights.m[qualify("alpha", "s1")]
		joined := f != nil && f.dups == 1
		s.turnFlights.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second request did not join the first")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	a, b := <-out, <-out
	if a.err != nil || b.err != nil || len(a.turns) != 2 || !reflect.DeepEqual(a.turns, b.turns) {
		t.Fatalf("results %+v / %+v", a, b)
	}
	for _, mid := range []string{"m1", "m2", "m3", "m4"} {
		if n := p.count(mid); n != 1 {
			t.Fatalf("%s looked up %d times", mid, n)
		}
	}
	// the flight is over: the next request computes anew (only the live call)
	if _, err := s.turns(p, "s1"); err != nil || p.count("m4") != 2 || p.count("m1") != 1 {
		t.Fatalf("after the flight: err %v, m4 %d, m1 %d", err, p.count("m4"), p.count("m1"))
	}
}

// countingBatcher is a countingProvider that also resolves triggers in
// batches (the path every real provider takes); while batchErr is set every
// SessionTriggers call fails.
type countingBatcher struct {
	*countingProvider
	asked    [][]string
	batchErr error
}

func (b *countingBatcher) SessionTriggers(sid string, calls []provider.CallRec) (map[string]*provider.TriggerResp, error) {
	var mids []string
	for _, c := range calls {
		mids = append(mids, c.Mid)
	}
	b.mu.Lock()
	b.asked = append(b.asked, mids)
	err := b.batchErr
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	b.fakeProvider.mu.Lock()
	defer b.fakeProvider.mu.Unlock()
	out := map[string]*provider.TriggerResp{}
	for _, c := range calls {
		if t := b.triggers[c.Mid]; t != nil {
			out[c.Mid] = t
		}
	}
	return out, nil
}

func (b *countingBatcher) batches() [][]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([][]string(nil), b.asked...)
}

func TestSessionTurnsBatched(t *testing.T) {
	p := &countingBatcher{countingProvider: &countingProvider{fakeProvider: turnsSession(), n: map[string]int{}}}
	s := newServer(false, []provider.Provider{p})
	ts, err := s.turns(p, "s1")
	if err != nil || len(ts) != 2 || ts[0].You != "fix the bug" || ts[0].AI != "which one?" ||
		ts[1].You != "the first" || ts[1].AI != "working" {
		t.Fatalf("turns %+v err %v", ts, err)
	}
	// the live last call is asked again, finished calls come from the cache
	p.setReply("m4", "done now")
	if ts, err = s.turns(p, "s1"); err != nil || ts[1].AI != "done now" {
		t.Fatalf("live reply not re-read: %+v err %v", ts, err)
	}
	if want := [][]string{{"m1", "m2", "m3", "m4"}, {"m4"}}; !reflect.DeepEqual(p.batches(), want) {
		t.Fatalf("batches %v, want %v", p.batches(), want)
	}
	for _, mid := range []string{"m1", "m2", "m3", "m4"} {
		if n := p.count(mid); n != 0 {
			t.Fatalf("%s looked up per call %d times", mid, n)
		}
	}
}

func TestSessionTurnsSettledLastCallCached(t *testing.T) {
	p := &settledProvider{countingProvider: &countingProvider{fakeProvider: turnsSession(), n: map[string]int{}}}
	p.fakeProvider.mu.Lock()
	p.calls["s1"][3].End = 4500 // the last call finished
	p.fakeProvider.mu.Unlock()
	s := newServer(false, []provider.Provider{p})
	ts, err := s.turns(p, "s1")
	if err != nil || len(ts) != 2 || ts[1].AI != "working" {
		t.Fatalf("turns %+v err %v", ts, err)
	}
	// the settled last call is read once: a later reply change stays unseen
	p.setReply("m4", "done now")
	if ts, err = s.turns(p, "s1"); err != nil || ts[1].AI != "working" {
		t.Fatalf("settled reply re-read: %+v err %v", ts, err)
	}
	if n := p.count("m4"); n != 1 {
		t.Fatalf("settled m4 looked up %d times, want 1", n)
	}
	// the session goes on: the new last call is in flight (End 0), re-read
	p.fakeProvider.mu.Lock()
	p.calls["s1"] = append(p.calls["s1"], provider.CallRec{Mid: "m5", Time: 6000, Ctx: 500, Hu: provider.TrigText})
	p.triggers["m5"] = &provider.TriggerResp{Case: "user", Parts: []any{provider.TextPart("next")}, Reply: []any{provider.TextPart("running")}}
	p.fakeProvider.mu.Unlock()
	if ts, err = s.turns(p, "s1"); err != nil || len(ts) != 3 || ts[2].AI != "running" {
		t.Fatalf("turns %+v err %v", ts, err)
	}
	p.setReply("m5", "done now")
	if ts, err = s.turns(p, "s1"); err != nil || ts[2].AI != "done now" {
		t.Fatalf("live reply not re-read: %+v err %v", ts, err)
	}
	if n := p.count("m4"); n != 1 {
		t.Fatalf("finished m4 looked up %d times, want 1", n)
	}
	if n := p.count("m5"); n != 2 {
		t.Fatalf("live m5 looked up %d times, want 2", n)
	}
}

func TestSessionTurnsBatchErrorReturned(t *testing.T) {
	p := &countingBatcher{
		countingProvider: &countingProvider{fakeProvider: turnsSession(), n: map[string]int{}},
		batchErr:         errors.New("batch failed"),
	}
	s := newServer(false, []provider.Provider{p})
	// a failed batch is reported, not retried call by call
	if _, err := s.turns(p, "s1"); err == nil {
		t.Fatal("want the batch error")
	}
	for _, m := range []string{"m1", "m2", "m3", "m4"} {
		if n := p.count(m); n != 0 {
			t.Fatalf("%s looked up %d times per call, want 0", m, n)
		}
	}
	// nothing was cached: the next request asks for every call again
	_, _ = s.turns(p, "s1")
	if want := [][]string{{"m1", "m2", "m3", "m4"}, {"m1", "m2", "m3", "m4"}}; !reflect.DeepEqual(p.batches(), want) {
		t.Fatalf("batches %v, want %v", p.batches(), want)
	}
}

func TestTurnFlightsErrorShared(t *testing.T) {
	var g turnFlights
	started, release := make(chan struct{}), make(chan struct{})
	fail := errors.New("computation failed")
	first, second := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := g.do("k", func() ([]Turn, error) {
			close(started)
			<-release
			return nil, fail
		})
		first <- err
	}()
	<-started
	go func() {
		_, err := g.do("k", func() ([]Turn, error) {
			t.Error("the waiting request ran its own computation")
			return nil, nil
		})
		second <- err
	}()
	// wait until the second request has joined the first one's computation
	for deadline := time.Now().Add(5 * time.Second); ; {
		g.mu.Lock()
		f := g.m["k"]
		joined := f != nil && f.dups == 1
		g.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second request did not join the first")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	if err := <-first; err != fail {
		t.Fatalf("first request: %v", err)
	}
	if err := <-second; err != fail {
		t.Fatalf("waiting request: %v", err)
	}
	g.mu.Lock()
	n := len(g.m)
	g.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d flights left after the error", n)
	}
}
