package opencode

import (
	"database/sql"
	"log"
	"strings"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// realUserText reports whether a parsed text-part JSON carries real human text.
func realUserText(d map[string]any) (string, bool) {
	if d == nil || d["type"] != "text" {
		return "", false
	}
	s, _ := d["text"].(string)
	t := strings.TrimSpace(s)
	if t == "" || d["synthetic"] == true {
		return "", false
	}
	if strings.HasPrefix(t, "<system-reminder>") {
		return "", false
	}
	return t, true
}

// sessionPrompt collects the session's first real user text parts, in message
// order, stopping once the collected texts exceed 20000 characters.
func sessionPrompt(pool *sql.DB, sessionID string) ([]string, error) {
	st, err := openStore(pool)
	if err != nil {
		return nil, err
	}
	parts, err := st.parts(sessionID)
	if err != nil {
		return nil, err
	}
	texts := []string{}
	total := 0
	for _, p := range parts {
		if p.role != "user" {
			continue
		}
		if t, ok := realUserText(p.d); ok {
			texts = append(texts, t)
			if total += len([]rune(t)); total > 20000 {
				break
			}
		}
	}
	return texts, nil
}

// msgParts is what a session's parts say about its messages.
type msgParts struct {
	human map[string]provider.Trig // message id -> human input it carries
	asks  map[string]bool          // assistant messages with a question tool
	texts map[string][]string      // assistant message id -> its text parts
}

// humanTriggers maps message id -> the kind of human input a message carries:
// user text parts (text), user file parts (image), and completed question
// tool parts on assistant messages (question). It also collects the assistant
// messages that put a question tool to the human (in any status) and the
// assistant text parts, in part order.
func humanTriggers(parts []part) *msgParts {
	asks := map[string]bool{}
	texts := map[string][]string{}
	textMsgs := map[string]bool{}
	fileMsgs := map[string]bool{}
	questionMsgs := map[string]bool{}
	for _, p := range parts {
		mid, pd := p.mid, p.d
		if pd == nil {
			continue
		}
		switch p.role {
		case "user":
			if _, ok := realUserText(pd); ok {
				textMsgs[mid] = true
			}
			if pd["type"] == "file" {
				fileMsgs[mid] = true
			}
		case "assistant":
			if txt, _ := pd["text"].(string); pd["type"] == "text" && pd["synthetic"] != true {
				texts[mid] = append(texts[mid], txt)
			}
			if tool, _ := pd["tool"].(string); pd["type"] == "tool" && tool == "question" {
				asks[mid] = true
				if sub(pd, "state")["status"] == "completed" {
					questionMsgs[mid] = true
				}
			}
		}
	}
	out := map[string]provider.Trig{}
	for mid := range textMsgs {
		out[mid] = provider.TrigText
	}
	for mid := range questionMsgs {
		out[mid] = provider.TrigQuestion
	}
	for mid := range fileMsgs {
		if out[mid] == "" {
			out[mid] = provider.TrigImage
		}
	}
	return &msgParts{human: out, asks: asks, texts: texts}
}

// sessionCalls returns one record per assistant message that recorded token usage.
func sessionCalls(pool *sql.DB, sessionID string) ([]provider.CallRec, error) {
	st, err := openStore(pool)
	if err != nil {
		return nil, err
	}
	f, err := sessionFacts(st, sessionID)
	return f.calls, err
}

// sessionFacts returns one record per assistant message that recorded token
// usage, the session's max context size (fresh input + cache read + write)
// across all its assistant messages, its whole-history beats and the inputs
// of its live state, all from one read of the session's messages and parts.
func sessionFacts(st *store, sessionID string) (sessFacts, error) {
	msgs, err := st.messages(sessionID, 0)
	if err != nil {
		return sessFacts{}, err
	}
	parts, err := st.parts(sessionID)
	if err != nil {
		return sessFacts{}, err
	}
	mp := humanTriggers(parts)
	calls := []provider.CallRec{}
	var maxCtx int64
	var prev *msg
	// A call also asks when it ends the turn (a human message or the session
	// end follows) with a question in its text.
	last := -1
	var texts []string
	endTurn := func() {
		if last >= 0 && provider.AsksInText(texts) {
			calls[last].Ask = true
		}
	}
	for _, m := range msgs {
		d := m.d
		if r := m.role(); d != nil && r != "user" && r != "assistant" {
			continue // v2 bookkeeping: idle, compaction, model switches, ...
		}
		if d != nil && d["role"] == "user" {
			if t := mp.human[m.id]; t == provider.TrigText || t == provider.TrigImage {
				endTurn()
			}
			last, texts = -1, nil
		}
		if d != nil && d["role"] == "assistant" {
			t := sub(d, "tokens")
			cache := sub(t, "cache")
			in := num(t["input"])
			cr := num(cache["read"])
			cw := num(cache["write"])
			out := num(t["output"])
			reason := num(t["reasoning"])
			if ctx := in + cr + cw; ctx > maxCtx {
				maxCtx = ctx
			}
			if in != 0 || cr != 0 || cw != 0 || out != 0 || reason != 0 {
				var hu provider.Trig
				if prev != nil {
					hu = mp.human[prev.id]
				}
				mdl, _ := d["modelID"].(string)
				tm := sub(d, "time")
				var dur, end int64
				if c, e := num(tm["created"]), num(tm["completed"]); c > 0 && e > c {
					dur, end = e-c, e
				}
				calls = append(calls, provider.CallRec{
					Mid: m.id, Time: m.created, In: in, Cr: cr, Cw: cw,
					Out: out, Reason: reason, Ctx: in + cr + cw,
					Hu: hu, Ask: mp.asks[m.id], Model: mdl, Dur: dur, End: end,
				})
				last, texts = len(calls)-1, nil
			}
			if last >= 0 {
				texts = append(texts, mp.texts[m.id]...)
			}
		}
		prev = &m
	}
	endTurn()
	beats, inflight := beatsFromMsgs(msgs)
	live := lastLiveMsg(msgs)
	var lastParts []map[string]any
	if live != nil {
		for _, p := range parts {
			if p.mid == live.id {
				lastParts = append(lastParts, p.d)
			}
		}
	}
	return sessFacts{
		calls: calls, maxCtx: maxCtx, beats: beats, inflight: inflight,
		last: live, lastParts: lastParts, rows: st.rows,
	}, nil
}

// sessionSegments lists the spans a session spent in tools (state start to
// end), waiting for the human (question tool) and waiting for a subagent (task
// tool, whose span covers the child session's run). A tool still running
// ends at nowMS.
func sessionSegments(pool *sql.DB, sessionID string, nowMS int64) ([]provider.Seg, error) {
	store, err := openStore(pool)
	if err != nil {
		return nil, err
	}
	parts, err := store.parts(sessionID)
	if err != nil {
		return nil, err
	}
	segs := []provider.Seg{}
	for _, p := range parts {
		mid, d := p.mid, p.d
		if d == nil || d["type"] != "tool" {
			continue
		}
		st := sub(d, "state")
		tm := sub(st, "time")
		start, end := num(tm["start"]), num(tm["end"])
		run := st["status"] == "running" && end <= 0
		if run {
			end = nowMS
		}
		if start <= 0 || end <= start {
			continue
		}
		tool, _ := d["tool"].(string)
		seg := provider.Seg{Kind: provider.SegTool, Start: start, End: end, Mid: mid, Name: tool, Err: st["status"] == "error",
			Input: provider.ToolInput(st["input"]), Output: provider.ToolOutput(st["output"]), Run: run}
		switch {
		case tool == "task" || tool == "subagent": // v1 task, v2 subagent
			seg.Kind = provider.SegSub
			md, in := sub(st, "metadata"), sub(st, "input")
			seg.Sub, _ = md["sessionId"].(string)
			if seg.Sub == "" {
				seg.Sub, _ = md["sessionID"].(string)
			}
			if t, _ := in["subagent_type"].(string); t != "" {
				seg.Name = t
			} else if t, _ := in["agent"].(string); t != "" {
				seg.Name = t
			}
		case provider.IsAskTool(tool):
			seg.Kind = provider.SegHuman
		}
		segs = append(segs, seg)
	}
	return segs, nil
}

// callReply collects what an assistant message showed the human: its text
// parts and its question tool parts, or nil when there are none.
func callReply(st *store, messageID string) ([]any, error) {
	pds, err := st.partsOf(messageID)
	if err != nil {
		return nil, err
	}
	var parts []any
	for _, pj := range pds {
		if pj == nil {
			continue
		}
		tool, _ := pj["tool"].(string)
		switch {
		case pj["type"] == "text" && pj["synthetic"] != true:
			if txt, _ := pj["text"].(string); strings.TrimSpace(txt) != "" {
				t, cut := provider.Clip(txt)
				parts = append(parts, provider.TriggerPartText{Kind: "text", Text: t, Cut: cut})
			}
		case pj["type"] == "tool" && provider.IsAskTool(tool):
			st := sub(pj, "state")
			inS, cutI := provider.Clip(st["input"])
			outS, cutO := provider.Clip(st["output"])
			parts = append(parts, provider.TriggerPartTool{
				Kind: "tool", Tool: tool, Status: st["status"],
				Input: inS, CutI: cutI, Output: outS, CutO: cutO,
			})
		}
	}
	return parts, nil
}

// callTrigger returns the message content preceding the given assistant message.
func callTrigger(pool *sql.DB, messageID string) (*provider.TriggerResp, error) {
	st, err := openStore(pool)
	if err != nil {
		return nil, err
	}
	m, ok, err := st.message(messageID)
	if err != nil || !ok {
		return nil, err
	}
	if m.d == nil || m.d["role"] != "assistant" {
		return nil, nil
	}
	msgs, err := st.messages(m.sid, 0)
	if err != nil {
		return nil, err
	}
	// the message before this one; v2 bookkeeping messages (idle, model
	// switches, ...) do not count
	var prev *msg
	for i := range msgs {
		if msgs[i].id == messageID {
			break
		}
		if countsAsPrev(msgs[i]) {
			prev = &msgs[i]
		}
	}
	return triggerAfter(st, messageID, prev)
}

// sessionTriggers resolves the triggers of the given assistant messages of
// session sid with one read of its messages (callTrigger reads all of them
// per call). Messages that are not assistant messages of sid are left out.
func sessionTriggers(pool *sql.DB, sid string, mids []string) (map[string]*provider.TriggerResp, error) {
	st, err := openStore(pool)
	if err != nil {
		return nil, err
	}
	msgs, err := st.messages(sid, 0)
	if err != nil {
		return nil, err
	}
	want := make(map[string]bool, len(mids))
	for _, mid := range mids {
		want[mid] = true
	}
	out := make(map[string]*provider.TriggerResp, len(mids))
	var prev *msg
	for i := range msgs {
		m := msgs[i]
		if want[m.id] && m.d != nil && m.d["role"] == "assistant" {
			// one unreadable call is left out (its text stays empty), not
			// the whole batch
			if res, err := triggerAfter(st, m.id, prev); err != nil {
				log.Printf("opencode: trigger of %s: %v", m.id, err)
			} else {
				out[m.id] = res
			}
		}
		if countsAsPrev(m) {
			prev = &msgs[i]
		}
	}
	return out, nil
}

// countsAsPrev reports whether m can be what preceded a call: v2 bookkeeping
// messages (idle, model switches, ...) do not count.
func countsAsPrev(m msg) bool {
	r := m.role()
	return r == "user" || r == "assistant" || m.d == nil
}

// triggerAfter builds the trigger of assistant message messageID, prev being
// the message before it (nil when it starts the session).
func triggerAfter(st *store, messageID string, prev *msg) (*provider.TriggerResp, error) {
	reply, err := callReply(st, messageID)
	if err != nil {
		return nil, err
	}
	if prev == nil {
		return &provider.TriggerResp{Case: "start", Time: nil, Parts: []any{}, Reply: reply}, nil
	}
	pd := prev.d
	pds, err := st.partsOf(prev.id)
	if err != nil {
		return nil, err
	}
	var parts []any
	for _, pj := range pds {
		if pj == nil {
			continue
		}
		switch pj["type"] {
		case "text":
			if txt, _ := pj["text"].(string); txt != "" {
				parts = append(parts, provider.TextPart(txt))
			}
		case "tool":
			st := sub(pj, "state")
			parts = append(parts, provider.ToolPart(pj["tool"], st["status"], st["input"], st["output"]))
		}
	}
	if parts == nil {
		parts = []any{}
	}
	res := &provider.TriggerResp{Time: prev.created, Parts: parts, Reply: reply}
	if pd["role"] == "user" {
		res.Case = "user"
	} else {
		res.Case = "assistant"
	}
	return res, nil
}
