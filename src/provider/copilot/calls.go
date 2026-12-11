package copilot

import (
	"fmt"
	"strings"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// promptCap mirrors the claude provider: stop collecting user texts once their
// combined length passes this many characters.
const promptCap = 20000

func (st *stream) humanBefore(i int) provider.Trig {
	if i > 0 && st.items[i-1].kind == kindUser && st.items[i-1].human {
		return provider.TrigText
	}
	return provider.TrigNone
}

// asksAfter reports whether the tools run right after the assistant message at
// i include ask_user, i.e. that call put a question to the human.
func (st *stream) asksAfter(i int) bool {
	for j := i + 1; j < len(st.items) && st.items[j].kind == kindTool; j++ {
		if provider.IsAskTool(st.items[j].toolName) {
			return true
		}
	}
	return false
}

// sentAt is when the request of the assistant message at i went out: the
// time of the item before it (the user message or tool result that fed it, as
// beats has it), else from (the stream's start). It is clamped to no earlier
// than from and prevEnd (the end of the stream's previous call): overlapping
// call spans would be counted twice, and a forked stream may carry older
// inherited messages.
func (st *stream) sentAt(i int, from, prevEnd int64) int64 {
	start := from
	for j := i - 1; j >= 0; j-- {
		if t := st.items[j].timeMS; t > 0 {
			start = t
			break
		}
	}
	return max(start, from, prevEnd)
}

// withDur sets rec.Dur from the request start: Copilot records an assistant
// message when it ends, so Time is the finish and End stays 0.
func withDur(rec provider.CallRec, start int64) provider.CallRec {
	if start > 0 && rec.Time > start {
		rec.Dur = rec.Time - start
	}
	return rec
}

// pendingHuman is when the human sent a message that no assistant message
// answers yet, 0 when none.
func (st *stream) pendingHuman() int64 {
	if st == nil {
		return 0
	}
	var t int64
	for j := len(st.items) - 1; j >= 0; j-- {
		it := st.items[j]
		if it.kind == kindAssistant {
			return t // the first human message after the last reply
		}
		if it.kind == kindUser && it.human && it.timeMS > 0 {
			t = it.timeMS
		}
	}
	return 0 // no call yet: nothing to wait after
}

// streamStart is when a node's stream began: the subagent's start, or the
// session start for the root.
func (s *session) streamStart(agentID string) int64 {
	if agentID == "" {
		return s.startMS
	}
	if sa := s.subagents[agentID]; sa != nil {
		return sa.startMS
	}
	return 0
}

// calls returns one record per assistant API call of a node, in time order,
// with token fields from the node's token source only. Dur runs from the
// request's input (see sentAt) to Time, the reply.
func (s *session) calls(agentID string, td tokenData) []provider.CallRec {
	st := s.streams[agentID]
	if st == nil {
		st = &stream{}
	}
	from := s.streamStart(agentID)
	type msgPos struct {
		it    *item
		index int
	}
	var msgs []msgPos
	for i, it := range st.items {
		if it.kind == kindAssistant {
			msgs = append(msgs, msgPos{it, i})
		}
	}
	calls := []provider.CallRec{}
	var prevEnd int64 // end of the previous call, see sentAt
	_, otelOK := s.otelNodeTokens(agentID, td.otel)
	if rows := td.usage[usageKey{session: s.id, agent: agentID}]; !otelOK && len(rows) > 0 {
		// Rows carry no message id: pair them with assistant messages by order.
		for k, r := range rows {
			rec := provider.CallRec{
				Mid: fmt.Sprintf("row:%d", r.id), Time: r.timeMS,
				In: r.in, Cr: r.cr, Cw: r.cw, Out: r.out, Reason: r.reason,
				Ctx: r.in + r.cr + r.cw,
			}
			if k < len(msgs) {
				rec.Mid = msgs[k].it.mid
				if rec.Time == 0 {
					rec.Time = msgs[k].it.timeMS
				}
				rec.Hu = st.humanBefore(msgs[k].index)
				rec.Ask = st.asksAfter(msgs[k].index)
				rec = withDur(rec, st.sentAt(msgs[k].index, from, prevEnd))
			}
			prevEnd = max(prevEnd, rec.Time)
			calls = append(calls, rec)
		}
		return calls
	}
	for _, m := range msgs {
		rec := provider.CallRec{
			Mid: m.it.mid, Time: m.it.timeMS, Out: m.it.outTokens,
			Hu: st.humanBefore(m.index), Ask: st.asksAfter(m.index),
		}
		// Root calls take their matched span; subagent spans are per run, so
		// subagent calls (and unmatched root calls) keep output only.
		if otelOK && agentID == "" {
			if o, ok := s.otelFor(agentID, m.index, m.it, td.otel); ok {
				rec.In, rec.Cr, rec.Cw, rec.Out, rec.Reason, rec.Ctx = o.fresh(), o.cr, o.cw, o.out, o.reason, o.input
			}
		}
		rec = withDur(rec, st.sentAt(m.index, from, prevEnd))
		prevEnd = max(prevEnd, rec.Time)
		calls = append(calls, rec)
	}
	return calls
}

// prompt returns the root's user messages, or the task prompt that started a subagent.
func (s *session) prompt(agentID string) []string {
	texts := []string{}
	if agentID != "" {
		if t := s.tasks[agentID]; t != nil && t.prompt != "" {
			texts = append(texts, t.prompt)
		}
		return texts
	}
	total := 0
	for _, it := range s.streams[""].items {
		if it.kind != kindUser || !it.human {
			continue
		}
		texts = append(texts, it.text)
		if total += len([]rune(it.text)); total > promptCap {
			break
		}
	}
	return texts
}

// reply collects what the assistant message at i showed the human: its text
// and the ask_user tools run right after it, or nil when there are none.
func (st *stream) reply(i int) []any {
	var parts []any
	if txt := st.items[i].text; strings.TrimSpace(txt) != "" {
		parts = append(parts, provider.TextPart(txt))
	}
	for j := i + 1; j < len(st.items) && st.items[j].kind == kindTool; j++ {
		if t := st.items[j]; provider.IsAskTool(t.toolName) {
			parts = append(parts, provider.ToolPart(t.toolName, t.status, t.toolIn, t.toolOut))
		}
	}
	return parts
}

// trigger reports what preceded the assistant call mid: the user message, or
// the tool executions since the previous assistant message. ok is false when
// mid is not in this session.
func (s *session) trigger(mid string) (*provider.TriggerResp, bool) {
	ref, ok := s.mids[mid]
	if !ok {
		return nil, false
	}
	st := s.streams[ref.agent]
	res, ok := s.triggerOf(st, ref.index)
	if res != nil {
		res.Reply = st.reply(ref.index)
	}
	return res, ok
}

func (s *session) triggerOf(st *stream, index int) (*provider.TriggerResp, bool) {
	j := index - 1
	for j >= 0 && st.items[j].kind == kindTool {
		j--
	}
	if tools := st.items[j+1 : index]; len(tools) > 0 {
		parts := []any{}
		for _, t := range tools {
			var name any = "tool"
			if t.toolName != "" {
				name = t.toolName
			}
			parts = append(parts, provider.ToolPart(name, t.status, t.toolIn, t.toolOut))
		}
		return &provider.TriggerResp{Case: "assistant", Time: tools[len(tools)-1].timeMS, Parts: parts}, true
	}
	switch {
	case j >= 0 && st.items[j].kind == kindUser:
		u := st.items[j]
		parts := []any{}
		if u.text != "" {
			parts = append(parts, provider.TextPart(u.text))
		}
		return &provider.TriggerResp{Case: "user", Time: u.timeMS, Parts: parts}, true
	case j >= 0:
		return &provider.TriggerResp{Case: "assistant", Time: st.items[j].timeMS, Parts: []any{}}, true
	}
	return &provider.TriggerResp{Case: "start", Time: nil, Parts: []any{}}, true
}
