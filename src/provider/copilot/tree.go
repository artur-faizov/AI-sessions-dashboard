package copilot

import (
	"cmp"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// activeWindowMS bounds how old the last event of a locked session may be for
// it to count as active; lock files can outlive a crashed CLI process.
const activeWindowMS = 10 * 60 * 1000

func (p *Provider) buildTree(nowMS, beatsFrom int64) []*provider.SessionNode {
	p.mu.Lock()
	defer p.mu.Unlock()
	td := p.loadTokens()
	roots := []*provider.SessionNode{}
	for _, s := range p.scan() {
		roots = append(roots, s.tree(nowMS, beatsFrom, td))
	}
	sort.SliceStable(roots, func(i, j int) bool { return roots[i].Created > roots[j].Created })
	return roots
}

func hasLock(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if n := e.Name(); strings.HasPrefix(n, "inuse.") && strings.HasSuffix(n, ".lock") {
			return true
		}
	}
	return false
}

func nodeID(sid, agentID string) string {
	if agentID == "" {
		return sid
	}
	return sid + "/" + agentID
}

// beats spans each assistant reply from the event before it (the user message
// or tool result that sent the request) to the reply itself.
func (st *stream) beats() []provider.Beat {
	beats := []provider.Beat{}
	if st == nil {
		return beats
	}
	var prevMS int64
	for _, it := range st.items {
		if it.kind == kindAssistant && it.timeMS > 0 {
			b := provider.Beat{it.timeMS, it.timeMS}
			if prevMS > 0 && prevMS < b[0] {
				b[0] = prevMS
			}
			beats = append(beats, b)
		}
		if it.timeMS > 0 {
			prevMS = it.timeMS
		}
	}
	sort.Slice(beats, func(i, j int) bool { return beats[i][0] < beats[j][0] })
	return beats
}

func setTokens(n *provider.SessionNode, t nodeTokens) {
	n.In, n.Out, n.Cr, n.Cw, n.Reason, n.MaxCtx = t.in, t.out, t.cr, t.cw, t.reason, t.maxctx
}

// tree builds the root node of one session with its subagent subtree.
func (s *session) tree(nowMS, beatsFrom int64, td tokenData) *provider.SessionNode {
	locked := hasLock(s.dir)
	root := s.rootNode(nowMS, locked)
	rootCalls := s.calls("", td)
	root.StartCtx = provider.StartCtx(rootCalls)
	calls := map[*provider.SessionNode][]provider.CallRec{root: rootCalls}
	agents := map[*provider.SessionNode]string{root: ""}
	rootTokens := s.nodeTokens("", td)
	setTokens(root, rootTokens)

	nodes := map[string]*provider.SessionNode{"": root}
	for _, id := range s.order {
		n := s.subagentNode(s.subagents[id], root.Dir, nowMS, locked)
		setTokens(n, s.nodeTokens(id, td))
		calls[n] = s.calls(id, td)
		agents[n] = id
		n.StartCtx = provider.StartCtx(calls[n])
		nodes[id] = n
	}
	for _, id := range s.order {
		parent := nodes[s.subagents[id].parent]
		parent.Children = append(parent.Children, nodes[id])
	}
	for _, n := range nodes {
		if provider.WantBeats(n, beatsFrom) {
			agent := ""
			if n != root {
				_, agent, _ = strings.Cut(n.ID, "/")
			}
			n.Beats = s.streams[agent].beats()
		}
	}

	provider.FillActive(root, func(n *provider.SessionNode) provider.ActivityInput {
		return provider.ActivityInput{Calls: calls[n], Pending: s.streams[agents[n]].pendingHuman()}
	})
	provider.FillSubtree(root, sortChildren)
	if rootTokens.shutdown && len(root.Children) > 0 {
		// Shutdown totals already include subagent spend: keep the root's own
		// share so that the subtree sum equals the shutdown totals.
		d := *root.Subtree
		root.In = max(rootTokens.in-(d.In-rootTokens.in), 0)
		root.Out = max(rootTokens.out-(d.Out-rootTokens.out), 0)
		root.Cr = max(rootTokens.cr-(d.Cr-rootTokens.cr), 0)
		root.Cw = max(rootTokens.cw-(d.Cw-rootTokens.cw), 0)
		root.Reason = max(rootTokens.reason-(d.Reason-rootTokens.reason), 0)
		provider.FillSubtree(root, sortChildren)
	}
	return root
}

func sortChildren(ns []*provider.SessionNode) {
	sort.SliceStable(ns, func(i, j int) bool { return ns[i].Created > ns[j].Created })
}

func (s *session) rootNode(nowMS int64, locked bool) *provider.SessionNode {
	st := s.streams[""]
	model := cmp.Or(st.lastModel, s.startModel)
	dir := cmp.Or(s.ws.cwd, s.startCwd, filepath.Base(s.dir))
	created := cmp.Or(s.ws.createdMS, s.startMS, s.firstMS)
	// workspace.yaml updated_at lags behind the event log, so take the later one.
	updated := max(s.ws.updatedMS, s.lastMS)
	n := &provider.SessionNode{
		ID:       s.id,
		Title:    cmp.Or(s.ws.name, "(untitled)"),
		Model:    provider.OptString(model),
		Dir:      dir,
		Created:  created,
		Updated:  updated,
		Active:   locked && s.lastMS > 0 && nowMS-s.lastMS < activeWindowMS,
		Dur:      max(updated-created, 0),
		Beats:    []provider.Beat{},
		Children: []*provider.SessionNode{},
		Source:   "copilot",
	}
	if created == 0 {
		n.Dur = 0
	}
	return n
}

func (s *session) subagentNode(sa *subagent, dir string, nowMS int64, locked bool) *provider.SessionNode {
	st := s.streams[sa.id]
	if st == nil {
		st = &stream{}
	}
	agent := cmp.Or(sa.name, "task")
	var desc string
	if t := s.tasks[sa.id]; t != nil {
		desc = t.description
	}
	created := cmp.Or(sa.startMS, st.firstMS)
	updated := cmp.Or(sa.endMS, st.lastMS)
	n := &provider.SessionNode{
		ID:       nodeID(s.id, sa.id),
		Parent:   nodeID(s.id, sa.parent),
		Title:    cmp.Or(desc, sa.displayName, agent),
		Agent:    agent,
		Model:    provider.OptString(cmp.Or(sa.model, st.lastModel)),
		Dir:      dir,
		Created:  created,
		Updated:  updated,
		Active:   locked && !sa.completed && st.lastMS > 0 && nowMS-st.lastMS < activeWindowMS,
		Beats:    []provider.Beat{},
		Children: []*provider.SessionNode{},
		Source:   "copilot",
	}
	switch {
	case sa.completed && sa.durationMS > 0:
		n.Dur = sa.durationMS
	case created > 0 && updated > created:
		n.Dur = updated - created
	}
	return n
}
