package opencode

import (
	"database/sql"
	"strings"

	"github.com/artur-faizov/token-monitor/src/provider"
	"github.com/artur-faizov/token-monitor/src/provider/capture"
)

// toolName names opencode captures in the capture store.
const toolName = "opencode"

// imageTokens is a rough token cost of one attached image (providers bill by
// pixels, which the DB does not record).
const imageTokens = 1600

// firstCall returns the message mid and its call record when mid is the
// first AI call of its session; ok is false otherwise.
func firstCall(st *store, mid string) (m msg, first provider.CallRec, ok bool, err error) {
	m, ok, err = st.message(mid)
	if err != nil || !ok {
		return m, first, false, err
	}
	f, err := sessionFacts(st, m.sid)
	if err != nil {
		return m, first, false, err
	}
	if len(f.calls) == 0 || f.calls[0].Mid != mid {
		return m, first, false, nil
	}
	return m, f.calls[0], true, nil
}

// firstCallContext tells what the input context of a session's first AI call
// was made of, or nil when mid is not that call. opencode stores only the user
// messages; the system prompt, tool schemas and instruction files (AGENTS.md)
// come from the latest capture of the session's folder when there is one
// (see CaptureContext), else they are the inferred rest of the call's context.
func firstCallContext(pool *sql.DB, mid string) (*provider.ContextResp, error) {
	st, err := openStore(pool)
	if err != nil {
		return nil, err
	}
	m, first, ok, err := firstCall(st, mid)
	if err != nil || !ok {
		return nil, err
	}
	msgs, err := st.messages(m.sid, 0)
	if err != nil {
		return nil, err
	}
	before := map[string]bool{} // the messages sent before the first call
	for _, x := range msgs {
		if x.id == mid {
			break
		}
		before[x.id] = true
	}
	parts, err := st.parts(m.sid)
	if err != nil {
		return nil, err
	}
	var items []provider.ContextItem
	for _, p := range parts {
		pd := p.d
		if pd == nil || p.role != "user" || !before[p.mid] {
			continue
		}
		switch pd["type"] {
		case "text":
			if t, ok := realUserText(pd); ok {
				items = append(items, provider.TextItem("user", "", t))
			} else if name, _ := pd["skill"].(string); name != "" {
				// v2: a skill attached to the prompt carries its full text
				items = append(items, provider.TextItem("skills", name, pd["text"].(string)))
			} else if s, _ := pd["text"].(string); strings.TrimSpace(s) != "" && pd["ignored"] != true {
				items = append(items, provider.TextItem("reminders", "", s))
			}
		case "file":
			// a text file's content reaches the model as a synthetic text part
			name, _ := pd["filename"].(string)
			if mime, _ := pd["mime"].(string); strings.HasPrefix(mime, "image/") {
				items = append(items, provider.ContextItem{Kind: "files", Label: name, Tokens: imageTokens, Est: provider.EstText})
			}
		}
	}
	dir, err := st.sessionDir(m.sid)
	if err != nil {
		return nil, err
	}
	resp := &provider.ContextResp{Mid: mid, Ctx: first.Ctx, Capturable: dir != "" && captureSupported(installedVersion())}
	// a broken capture file just leaves the inferred split
	if c, err := capture.Load(toolName, dir); err == nil && c != nil {
		items = withCapture(first.Ctx, items, c.Items)
		resp.Capture = c.Info()
	}
	resp.Items = provider.FitContext(first.Ctx, items)
	return resp, nil
}

// withCapture adds the captured prefix items to the items read from the DB.
// The capture's own user message ("hi") is dropped: the DB has the real
// one. The capture is a fresh session's prefix, estimated in tokens, so
// when it does not fit next to the DB items it is scaled down to the room
// left in the call's real context.
func withCapture(ctx int64, db, captured []provider.ContextItem) []provider.ContextItem {
	var extra []provider.ContextItem
	for _, it := range captured {
		if it.Kind != "user" {
			extra = append(extra, it)
		}
	}
	room := max(ctx-provider.SumTokens(db), 0)
	if provider.SumTokens(extra) > room {
		provider.ScaleTokens(extra, room)
	}
	return append(db, extra...)
}

func (p *Provider) CallContext(mid string) (out *provider.ContextResp, err error) {
	err = p.withPool(func(pool *sql.DB) error {
		out, err = firstCallContext(pool, mid)
		return err
	})
	return out, err
}
