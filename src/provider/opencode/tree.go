package opencode

import (
	"database/sql"
	"encoding/json"
	"sort"

	"github.com/artur-faizov/token-monitor/src/provider"
)

type nullable = sql.NullString

func ns(v sql.NullString) any {
	if !v.Valid {
		return nil
	}
	return v.String
}

// decodeData parses a message/part data JSON column into a generic value map.
func decodeData(s string) map[string]any {
	var d map[string]any
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		return nil
	}
	return d
}

func num(v any) int64 {
	switch t := v.(type) {
	case float64:
		return int64(t)
	case int64:
		return t
	case int:
		return int64(t)
	case json.Number:
		i, _ := t.Int64()
		return i
	case string:
		return 0
	}
	return 0
}

func sub(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	return nil
}

// sessionMaxContexts computes per-session max context size (fresh input + cache
// read + write) across that session's own AI calls, for non-archived sessions.
func sessionMaxContexts(st *store) (map[string]int64, error) {
	out := map[string]int64{}
	err := st.eachAssistant(func(sid string, d map[string]any) {
		t := sub(d, "tokens")
		cache := sub(t, "cache")
		ctx := num(t["input"]) + num(cache["read"]) + num(cache["write"])
		if ctx > 0 && ctx > out[sid] {
			out[sid] = ctx
		}
	})
	return out, err
}

// sessionBeats returns the session's own AI calls (sent, finished) since sinceMs.
// A call still in flight has no completion time yet and ends at 0; only the
// last call of an active session can be in flight, other unfinished ones were
// abandoned and are dropped.
func sessionBeats(st *store, sessionID string, sinceMs int64, active bool) ([]provider.Beat, error) {
	msgs, err := st.messages(sessionID, sinceMs)
	if err != nil {
		return nil, err
	}
	var beats []provider.Beat
	for _, m := range msgs {
		d := m.d
		if d == nil || d["role"] != "assistant" {
			continue
		}
		t := sub(d, "tokens")
		cache := sub(t, "cache")
		end := num(sub(d, "time")["completed"])
		if end == 0 || num(t["input"]) != 0 || num(t["output"]) != 0 || num(t["reasoning"]) != 0 ||
			num(cache["read"]) != 0 || num(cache["write"]) != 0 {
			beats = append(beats, provider.Beat{m.created, end})
		}
	}
	sort.Slice(beats, func(i, j int) bool { return beats[i][0] < beats[j][0] })
	kept := beats[:0]
	for i, b := range beats {
		if b[1] != 0 || active && i == len(beats)-1 {
			kept = append(kept, b)
		}
	}
	return kept, nil
}

func buildTree(pool *sql.DB, nowMS int64) ([]*provider.SessionNode, error) {
	st, err := openStore(pool)
	if err != nil {
		return nil, err
	}
	maxctx, err := sessionMaxContexts(st)
	if err != nil {
		return nil, err
	}
	srows, err := st.sessions()
	if err != nil {
		return nil, err
	}
	nodes := map[string]*provider.SessionNode{}
	for _, r := range srows {
		var (
			id, dir                                   = r.id, r.dir
			parent, title, agent, model               = r.parent, r.title, r.agent, r.model
			in, out, reason, cr, cw, created, updated = r.in, r.out, r.reason, r.cr, r.cw, r.created, r.updated
		)
		var modelV any
		if model.Valid {
			modelV = model.String
			var parsed any
			if json.Unmarshal([]byte(model.String), &parsed) == nil {
				modelV = parsed
			}
		}
		upd := updated
		n := &provider.SessionNode{
			ID:       id,
			Parent:   ns(parent),
			Title:    titleString(title),
			Agent:    ns(agent),
			Model:    modelV,
			Dir:      dir,
			MaxCtx:   maxctx[id],
			In:       in,
			Out:      out,
			Reason:   reason,
			Cr:       cr,
			Cw:       cw,
			Created:  created,
			Updated:  upd,
			Active:   upd > 0 && nowMS-upd < provider.ActiveWindowMS,
			Dur:      upd - created,
			Beats:    []provider.Beat{},
			Children: []*provider.SessionNode{},
			Source:   "opencode",
		}
		if k := modelKey(model); k != "" {
			n.ByModel = map[string]*provider.SubtreeSums{k: {In: in, Out: out, Reason: reason, Cr: cr, Cw: cw}}
		}
		nodes[id] = n
		if n := nodes[id]; n.Dur < 0 {
			n.Dur = 0
		}
	}

	var roots []*provider.SessionNode
	for _, n := range nodes {
		if p, ok := n.Parent.(string); ok {
			if parent, exists := nodes[p]; exists {
				parent.Children = append(parent.Children, n)
				continue
			}
		}
		roots = append(roots, n)
	}

	for _, n := range nodes {
		calls, err := storeCalls(st, n.ID)
		if err != nil {
			return nil, err
		}
		n.Dur = provider.ActiveDur(n.Dur, calls)
	}

	provider.DropClosed(roots, provider.ProcDirs("opencode"))
	var children map[string][]int64
	for _, n := range nodes {
		if n.Active {
			if children == nil {
				children = provider.ProcChildren("opencode")
			}
			state, err := storeState(st, n.ID, nowMS, children[n.Dir])
			if err != nil {
				return nil, err
			}
			n.State = state
		}
		if n.Active || nowMS-n.Updated < provider.BeatWindowMS {
			beats, err := sessionBeats(st, n.ID, nowMS-provider.BeatWindowMS, n.Active)
			if err != nil {
				return nil, err
			}
			if beats == nil {
				beats = []provider.Beat{}
			}
			n.Beats = beats
		}
	}

	var fill func(n *provider.SessionNode) provider.SubtreeSums
	fill = func(n *provider.SessionNode) provider.SubtreeSums {
		t := provider.SubtreeSums{In: n.In, Out: n.Out, Reason: n.Reason, Cr: n.Cr, Cw: n.Cw}
		for _, c := range n.Children {
			st := fill(c)
			t.In += st.In
			t.Out += st.Out
			t.Reason += st.Reason
			t.Cr += st.Cr
			t.Cw += st.Cw
			if n.ByModel == nil {
				n.ByModel = map[string]*provider.SubtreeSums{}
			}
			provider.ByModelMerge(n.ByModel, c.ByModel)
		}
		n.Subtree = &t
		sort.Slice(n.Children, func(i, j int) bool {
			return (n.Children[i].Created) > (n.Children[j].Created)
		})
		return t
	}
	for _, r := range roots {
		fill(r)
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].Created > roots[j].Created })
	if roots == nil {
		roots = []*provider.SessionNode{}
	}
	return roots, nil
}

func titleString(t sql.NullString) string {
	if t.Valid && t.String != "" {
		return t.String
	}
	return "(untitled)"
}

// modelKey extracts a stable per-model key from the raw session model column:
// the modelID of a JSON object, else the raw string.
func modelKey(v sql.NullString) string {
	if !v.Valid || v.String == "" {
		return ""
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(v.String), &parsed); err == nil {
		if s, ok := parsed["modelID"].(string); ok && s != "" {
			return s
		}
		if s, ok := parsed["id"].(string); ok && s != "" {
			return s
		}
		return ""
	}
	return v.String
}
