package provider

import "sort"

// CallEnd is when a call finished: End when the provider sets it (opencode
// records the start in Time, Claude the first streamed line), else Time.
func CallEnd(c CallRec) int64 {
	if c.End != 0 {
		return c.End
	}
	return c.Time
}

// CallStart is when a call's request went out: CallEnd minus Dur (CallEnd
// when the duration is unknown).
func CallStart(c CallRec) int64 { return CallEnd(c) - c.Dur }

// Span is a time interval [from, to] in unix ms.
type Span [2]int64

// Activity is how a session spent its time, read from its own calls (sorted
// by time, as SessionCalls returns them).
type Activity struct {
	// Waits are the human waits: from the end of the previous call to the
	// start of a call triggered by human input (or to pending human input,
	// see ActivityOf).
	Waits []Span
	// Busy are the exchanges: from the start of the first call (or of a
	// human-triggered one) to the end of the last call before the next
	// human-triggered one. They include the tool runs between calls but not
	// the waits nor the idle tail after the last call.
	Busy []Span
}

// ActivityOf splits calls into human waits and busy exchanges. pending is when
// human input was sent after the last call and is not answered by a recorded
// call yet (0 when none): the wait up to it counts at once, while the reply is
// still on its way, so the session's wall time (which already includes the
// input) does not jump by the whole wait for the seconds of model latency.
// Calls without a valid time (CallEnd <= 0) are skipped: a busy span from the
// epoch would cover every wait.
func ActivityOf(calls []CallRec, pending int64) Activity {
	var a Activity
	var end int64 // latest end so far
	for _, c := range calls {
		e := CallEnd(c)
		if e <= 0 {
			continue
		}
		s := CallStart(c)
		if s <= 0 || s > e {
			s = e
		}
		if len(a.Busy) == 0 {
			a.Busy = append(a.Busy, Span{s, e})
		} else if c.Hu != TrigNone {
			if s > end {
				a.Waits = append(a.Waits, Span{end, s})
			}
			a.Busy = append(a.Busy, Span{s, e})
		}
		b := &a.Busy[len(a.Busy)-1]
		b[0] = min(b[0], s)
		b[1] = max(b[1], e)
		end = max(end, e)
	}
	if len(a.Busy) > 0 && pending > end {
		a.Waits = append(a.Waits, Span{end, pending})
	}
	return a
}

// ActivityInput is what FillActive reads of a session: its own calls (sorted
// by time, as SessionCalls returns them) and Pending, as for ActivityOf.
type ActivityInput struct {
	Calls   []CallRec
	Pending int64
}

// MergeSpans sorts spans and joins the overlapping ones, in place.
func MergeSpans(spans []Span) []Span {
	if len(spans) < 2 {
		return spans
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	out := spans[:1]
	for _, s := range spans[1:] {
		last := &out[len(out)-1]
		if s[0] <= last[1] {
			last[1] = max(last[1], s[1])
			continue
		}
		out = append(out, s)
	}
	return out
}

// Uncovered is the total length of gaps not covered by cover (merged, as
// MergeSpans returns it).
func Uncovered(gaps, cover []Span) int64 {
	var sum int64
	for _, g := range gaps {
		left := g[1] - g[0]
		// first cover span that ends after the gap starts
		k := sort.Search(len(cover), func(i int) bool { return cover[i][1] > g[0] })
		for ; k < len(cover) && cover[k][0] < g[1]; k++ {
			left -= min(cover[k][1], g[1]) - max(cover[k][0], g[0])
		}
		sum += max(left, 0)
	}
	return sum
}

// FillActive turns the wall-clock Dur of n and of every descendant into the
// active duration and records the subtracted time in Wait. A session's human
// waits (see Activity) are subtracted, except the parts during which a
// descendant session (a subagent, at any depth) was busy: the human typed
// while the AI kept working. A descendant counts as busy during its
// exchanges, so its idle tail and its own human waits do not. in returns a
// node's own calls and pending human input. It returns the busy spans of n's
// subtree, merged; call it once per freshly built tree (Dur must still be the
// wall time).
func FillActive(n *SessionNode, in func(*SessionNode) ActivityInput) []Span {
	var sub []Span
	for _, c := range n.Children {
		sub = append(sub, FillActive(c, in)...)
	}
	sub = MergeSpans(sub)
	x := in(n)
	a := ActivityOf(x.Calls, x.Pending)
	n.Wait = min(Uncovered(a.Waits, sub), max(n.Dur, 0))
	n.Dur = max(n.Dur-n.Wait, 0)
	return MergeSpans(append(sub, a.Busy...))
}

// FillActiveAll is FillActive over every root.
func FillActiveAll(roots []*SessionNode, in func(*SessionNode) ActivityInput) {
	for _, r := range roots {
		FillActive(r, in)
	}
}
