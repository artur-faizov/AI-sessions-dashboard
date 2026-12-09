package opencode

import (
	"database/sql"
	"strings"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// imageTokens is a rough token cost of one attached image (providers bill by
// pixels, which the DB does not record).
const imageTokens = 1600

// firstCallContext tells what the input context of a session's first AI call
// was made of, or nil when mid is not that call. opencode stores only the user
// messages; the system prompt, tool schemas and instruction files (AGENTS.md)
// are the inferred rest of the call's context.
func firstCallContext(pool *sql.DB, mid string) (*provider.ContextResp, error) {
	st, err := openStore(pool)
	if err != nil {
		return nil, err
	}
	m, ok, err := st.message(mid)
	if err != nil || !ok {
		return nil, err
	}
	f, err := sessionFacts(st, m.sid)
	if err != nil {
		return nil, err
	}
	calls := f.calls
	if len(calls) == 0 || calls[0].Mid != mid {
		return nil, nil
	}
	first := calls[0]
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
	return &provider.ContextResp{Mid: mid, Ctx: first.Ctx, Items: provider.FitContext(first.Ctx, items)}, nil
}

func (p *Provider) CallContext(mid string) (out *provider.ContextResp, err error) {
	err = p.withPool(func(pool *sql.DB) error {
		out, err = firstCallContext(pool, mid)
		return err
	})
	return out, err
}
