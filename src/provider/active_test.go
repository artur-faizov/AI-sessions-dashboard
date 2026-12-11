package provider

import (
	"reflect"
	"testing"
)

func TestCallStartEnd(t *testing.T) {
	for _, c := range []struct {
		name       string
		c          CallRec
		start, end int64
	}{
		{"claude: End set, Dur from the request", CallRec{Time: 1500, End: 2000, Dur: 1000}, 1000, 2000},
		{"opencode: Time is the start", CallRec{Time: 1000, End: 2000, Dur: 1000}, 1000, 2000},
		{"finish only, duration known", CallRec{Time: 2000, Dur: 500}, 1500, 2000},
		{"finish only", CallRec{Time: 2000}, 2000, 2000},
	} {
		if s, e := CallStart(c.c), CallEnd(c.c); s != c.start || e != c.end {
			t.Errorf("%s: start %d end %d, want %d %d", c.name, s, e, c.start, c.end)
		}
	}
}

// claudeCalls: Time is the first streamed line, End the last, Dur runs from
// the input line that sent the request.
var claudeCalls = []CallRec{
	{Time: 1500, End: 2000, Dur: 1000},                    // busy 1000..2000
	{Time: 5800, End: 6000, Dur: 500, Hu: TrigText},       // sent 5500: waited 2000..5500
	{Time: 6800, End: 7000, Dur: 500},                     // agent-driven: no wait
	{Time: 9500, End: 10000, Dur: 1000, Hu: TrigApproval}, // sent 9000: waited 7000..9000
}

// opencodeCalls: Time is the start, End the finish.
var opencodeCalls = []CallRec{
	{Time: 1000, End: 2000, Dur: 1000},
	{Time: 5500, End: 6000, Dur: 500, Hu: TrigText},
	{Time: 6500, End: 7000, Dur: 500},
	{Time: 9000, End: 10000, Dur: 1000, Hu: TrigApproval},
}

func TestActivityOf(t *testing.T) {
	want := Activity{
		Waits: []Span{{2000, 5500}, {7000, 9000}},
		Busy:  []Span{{1000, 2000}, {5500, 7000}, {9000, 10000}},
	}
	for name, calls := range map[string][]CallRec{"claude": claudeCalls, "opencode": opencodeCalls} {
		if got := ActivityOf(calls, 0); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	// a human-triggered call sent before the previous one ended waits for nothing
	if got := ActivityOf([]CallRec{{Time: 2000}, {Time: 3000, Dur: 1500, Hu: TrigText}}, 0); got.Waits != nil {
		t.Errorf("overlap: waits %v", got.Waits)
	}
	if got := ActivityOf(nil, 0); got.Waits != nil || got.Busy != nil {
		t.Errorf("no calls: %+v", got)
	}
}

// codexCalls: Time is the finish, Dur runs from the input that fed the call
// (Codex and Copilot record no End).
var codexCalls = []CallRec{
	{Time: 2000, Dur: 1000},
	{Time: 6000, Dur: 500, Hu: TrigText},
	{Time: 7000, Dur: 500},
	{Time: 10000, Dur: 1000, Hu: TrigApproval},
}

func TestActivityOfFinishOnlyCalls(t *testing.T) {
	want := Activity{
		Waits: []Span{{2000, 5500}, {7000, 9000}},
		Busy:  []Span{{1000, 2000}, {5500, 7000}, {9000, 10000}},
	}
	if got := ActivityOf(codexCalls, 0); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
	// without Dur the wait runs to the reply and swallows the model latency
	var bare []CallRec
	for _, c := range codexCalls {
		c.Dur = 0
		bare = append(bare, c)
	}
	if got := ActivityOf(bare, 0).Waits; !reflect.DeepEqual(got, []Span{{2000, 6000}, {7000, 10000}}) {
		t.Errorf("bare waits %v", got)
	}
}

func TestActivityOfSkipsCallsWithoutTime(t *testing.T) {
	calls := []CallRec{
		{Time: 0, Dur: 0},                       // bad timestamp: skipped
		{Time: 1500, End: 2000, Dur: 1000},      // first valid call: busy, no wait
		{Time: 0, Hu: TrigText},                 // skipped, its Hu too
		{Time: 6000, Dur: 500, Hu: TrigText},    // waited 2000..5500
		{Time: 7000, Dur: 9000},                 // start before the epoch: from its end
		{End: -5, Time: 8000, Hu: TrigApproval}, // negative end: skipped
	}
	want := Activity{
		Waits: []Span{{2000, 5500}},
		Busy:  []Span{{1000, 2000}, {5500, 7000}},
	}
	if got := ActivityOf(calls, 0); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
	// a parent's waits survive a subagent call without time
	calls2 := map[*SessionNode][]CallRec{}
	kid := &SessionNode{Dur: 100}
	calls2[kid] = []CallRec{{Time: 0}, {Time: 3000, Dur: 100}}
	root := &SessionNode{Dur: 9000, Children: []*SessionNode{kid}}
	calls2[root] = claudeCalls
	FillActive(root, func(n *SessionNode) ActivityInput { return ActivityInput{Calls: calls2[n]} })
	if root.Wait != 5400 { // 3500 + 2000 minus the kid's 100 ms
		t.Errorf("root wait %d", root.Wait)
	}
}

func TestActivityOfPendingHumanInput(t *testing.T) {
	// the human answered at 12000; the reply is not recorded yet
	got := ActivityOf(claudeCalls, 12000)
	want := Activity{
		Waits: []Span{{2000, 5500}, {7000, 9000}, {10000, 12000}},
		Busy:  []Span{{1000, 2000}, {5500, 7000}, {9000, 10000}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
	// input sent before the last call ended, or no call yet: no wait
	if got := ActivityOf(claudeCalls, 9500).Waits; len(got) != 2 {
		t.Errorf("early input: %v", got)
	}
	if got := ActivityOf(nil, 12000); got.Waits != nil {
		t.Errorf("no calls: %+v", got)
	}
	// the wall clock (1000..12000) no longer jumps by the idle wait
	n := &SessionNode{Dur: 11000}
	FillActive(n, func(*SessionNode) ActivityInput { return ActivityInput{Calls: claudeCalls, Pending: 12000} })
	if n.Wait != 7500 || n.Dur != 3500 {
		t.Errorf("pending: dur %d wait %d", n.Dur, n.Wait)
	}
}

func TestMergeSpansAndUncovered(t *testing.T) {
	got := MergeSpans([]Span{{50, 60}, {10, 20}, {15, 30}, {30, 35}, {40, 45}})
	if want := []Span{{10, 35}, {40, 45}, {50, 60}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("merge %v", got)
	}
	gaps := []Span{{0, 100}, {200, 300}, {400, 500}}
	for _, c := range []struct {
		name  string
		cover []Span
		want  int64
	}{
		{"none", nil, 300},
		{"fully", []Span{{150, 350}}, 200},
		{"partly", []Span{{250, 260}, {280, 320}}, 270},
		{"across two gaps", []Span{{50, 450}}, 100},
		{"outside", []Span{{100, 200}, {300, 400}}, 300},
	} {
		if got := Uncovered(gaps, c.cover); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestFillActiveSubtractsWaitsNotCoveredBySubagents(t *testing.T) {
	calls := map[*SessionNode][]CallRec{}
	node := func(wall int64, cs []CallRec, kids ...*SessionNode) *SessionNode {
		n := &SessionNode{Dur: wall, Children: kids}
		calls[n] = cs
		return n
	}
	get := func(n *SessionNode) ActivityInput { return ActivityInput{Calls: calls[n]} }

	// no children: both waits (3500 + 2000) count
	lone := node(9000, claudeCalls)
	FillActive(lone, get)
	if lone.Wait != 5500 || lone.Dur != 3500 {
		t.Fatalf("lone: dur %d wait %d", lone.Dur, lone.Wait)
	}

	// child A busy 2500..4000 and 3500..4500 (overlapping), grandchild busy
	// 4400..5000 under child B (itself busy 7500..7800, 300 ms into the
	// second wait 7000..9000 plus its own idle tail not counted).
	a := node(1000, []CallRec{{Time: 2500, End: 4000, Dur: 1500}, {Time: 3500, End: 4500, Dur: 1000}})
	a2 := node(0, []CallRec{{Time: 3600, End: 3700, Dur: 100}})
	g := node(600, []CallRec{{Time: 4400, End: 5000, Dur: 600}})
	b := node(5000, []CallRec{{Time: 7500, End: 7800, Dur: 300}}, g)
	root := node(9000, claudeCalls, a, a2, b)
	busy := FillActive(root, get)
	// wait 1 (2000..5500): covered 2500..5000 -> 1000 left; wait 2
	// (7000..9000): covered 7500..7800 -> 1700 left
	if root.Wait != 2700 || root.Dur != 6300 {
		t.Fatalf("root: dur %d wait %d", root.Dur, root.Wait)
	}
	if b.Wait != 0 || b.Dur != 5000 {
		t.Fatalf("child without waits changed: dur %d wait %d", b.Dur, b.Wait)
	}
	want := []Span{{1000, 2000}, {2500, 5000}, {5500, 7000}, {7500, 7800}, {9000, 10000}}
	if !reflect.DeepEqual(busy, want) {
		t.Fatalf("subtree busy %v", busy)
	}

	// waits longer than the wall clamp at 0
	short := node(1000, claudeCalls)
	FillActive(short, get)
	if short.Dur != 0 || short.Wait != 1000 {
		t.Fatalf("short: dur %d wait %d", short.Dur, short.Wait)
	}
}
