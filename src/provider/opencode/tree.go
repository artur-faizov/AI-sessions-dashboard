package opencode

import (
	"database/sql"
	"encoding/json"
	"sort"

	"github.com/artur-faizov/token-monitor/src/provider"
)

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

// beatsFromMsgs extracts the session's AI calls (sent, finished) from its
// messages: completed beats in send order, plus the trailing unfinished one
// (inflight, zero when there is none). A call still in flight has no
// completion time yet and ends at 0; only the last call of a session can be
// in flight, other unfinished ones were abandoned and are dropped.
func beatsFromMsgs(msgs []msg) (completed []provider.Beat, inflight provider.Beat) {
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
	for i, b := range beats {
		if b[1] != 0 {
			completed = append(completed, b)
		} else if i == len(beats)-1 {
			inflight = b
		}
	}
	return completed, inflight
}

// clipBeats cuts cached whole-history beats to the window starting at sinceMs;
// the unfinished trailing call is kept only for an active session. The cached
// slices are never modified.
func clipBeats(completed []provider.Beat, inflight provider.Beat, sinceMs int64, active bool) []provider.Beat {
	out := []provider.Beat{}
	for _, b := range completed {
		if b[0] >= sinceMs {
			out = append(out, b)
		}
	}
	if active && inflight[0] > 0 && inflight[0] >= sinceMs {
		out = append(out, inflight)
	}
	return out
}

func buildTree(pool *sql.DB, nowMS, beatsFrom int64, cc *callCache, vers map[string]sessVer) ([]*provider.SessionNode, error) {
	st, err := openStore(pool)
	if err != nil {
		return nil, err
	}
	st.vers = vers
	srows, err := st.sessions()
	if err != nil {
		return nil, err
	}
	nodes := map[string]*provider.SessionNode{}
	for _, r := range srows {
		var modelV any
		if r.model.Valid {
			modelV = r.model.String
			var parsed any
			if json.Unmarshal([]byte(r.model.String), &parsed) == nil {
				modelV = parsed
			}
		}
		n := &provider.SessionNode{
			ID:       r.id,
			Parent:   ns(r.parent),
			Title:    titleString(r.title),
			Agent:    ns(r.agent),
			Model:    modelV,
			Dir:      r.dir,
			In:       r.in,
			Out:      r.out,
			Reason:   r.reason,
			Cr:       r.cr,
			Cw:       r.cw,
			Created:  r.created,
			Updated:  r.updated,
			Active:   r.updated > 0 && nowMS-r.updated < provider.ActiveWindowMS,
			Dur:      max(r.updated-r.created, 0),
			Beats:    []provider.Beat{},
			Children: []*provider.SessionNode{},
			Source:   "opencode",
		}
		if k := modelKey(r.model); k != "" {
			n.ByModel = map[string]*provider.SubtreeSums{k: {In: r.in, Out: r.out, Reason: r.reason, Cr: r.cr, Cw: r.cw}}
		}
		nodes[r.id] = n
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

	keep := make(map[string]bool, len(nodes))
	facts := make(map[string]sessFacts, len(nodes))
	for _, n := range nodes {
		f, err := sessionFactsCached(st, n.ID, cc)
		if err != nil {
			return nil, err
		}
		n.MaxCtx = f.maxCtx
		n.StartCtx = provider.StartCtx(f.calls)
		keep[n.ID] = true
		facts[n.ID] = f
	}
	cc.prune(keep)

	provider.DropClosed(roots, provider.ProcDirs("opencode"))
	var children map[string][]int64
	for _, n := range nodes {
		f := facts[n.ID]
		if n.Active {
			if children == nil {
				children = provider.ProcChildren("opencode")
			}
			var d map[string]any
			if f.last != nil {
				d = f.last.d
			}
			n.State = deriveState(d, f.lastParts, nowMS, children[n.Dir])
		}
		if provider.WantBeats(n, beatsFrom) {
			n.Beats = clipBeats(f.beats, f.inflight, beatsFrom, n.Active)
		}
	}

	provider.FillActiveAll(roots, func(n *provider.SessionNode) provider.ActivityInput {
		return provider.ActivityInput{Calls: facts[n.ID].calls}
	})
	for _, r := range roots {
		provider.FillSubtree(r, sortCreated)
	}
	sortCreated(roots)
	if roots == nil {
		roots = []*provider.SessionNode{}
	}
	return roots, nil
}

func sortCreated(ns []*provider.SessionNode) {
	sort.Slice(ns, func(i, j int) bool { return ns[i].Created > ns[j].Created })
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
