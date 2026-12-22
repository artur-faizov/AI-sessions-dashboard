package dashboard

import (
	"io/fs"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// skillFilesMax caps the files listed per skill directory.
const skillFilesMax = 1000

// UsageSkill is a skill whose directory the records name: the files in it
// now (Files, relative, empty when the directory cannot be read here).
type UsageSkill struct {
	Name  string   `json:"name"`
	Dir   string   `json:"dir"`
	Files []string `json:"files"`
}

// getUsage serves /api/usage/<id>: the skills, subagents and hooks of a
// session and all its descendants, in time order, and the files read or
// searched inside the directories of the skills loaded in that tree.
func (s *server) getUsage(w http.ResponseWriter, id string) {
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "session id required, see /api/help"})
		return
	}
	now := time.Now().UnixMilli()
	nodes, err := s.mergedTreeFresh(now, provider.DefaultBeatsFrom(now), snapMaxAgeMS)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	n, _ := findNode(nodes, id, nil)
	if n == nil {
		if nodes, err = s.mergedTreeFresh(now, provider.DefaultBeatsFrom(now), -1); err == nil {
			n, _ = findNode(nodes, id, nil)
		}
	}
	if n == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found: " + id})
		return
	}
	items, skills := s.usageOf(n)
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "skills": skills})
}

// usageNode is what one session of the walked tree recorded.
type usageNode struct {
	n     *provider.SessionNode
	prov  string
	depth int
	us    []provider.Usage
	ops   []provider.FileOp
}

// usageOf collects the usage of root and its descendants, sorted by time.
// A file read or search counts as a skill file only when its path lies in
// the directory of a skill loaded somewhere in the tree (a subagent often
// reads the parts of a skill its launcher loaded).
func (s *server) usageOf(root *provider.SessionNode) ([]provider.Usage, []UsageSkill) {
	nodes := s.usageNodes(root)

	type skillDir struct {
		norm string
		sk   *UsageSkill
	}
	var dirs []skillDir
	seen := map[string]bool{}
	skills := []UsageSkill{}
	for _, un := range nodes {
		for _, u := range un.us {
			if u.Kind != provider.UsageSkillDir {
				continue
			}
			norm := provider.NormPath(u.Detail)
			if seen[norm] {
				continue
			}
			seen[norm] = true
			skills = append(skills, UsageSkill{Name: u.Name, Dir: u.Detail, Files: skillFiles(u.Local)})
			dirs = append(dirs, skillDir{norm: norm})
		}
	}
	// skills no longer grows: point the directories at their entries
	for i := range dirs {
		dirs[i].sk = &skills[i]
	}
	// longest directory first: a skill nested in another's directory wins
	sort.SliceStable(dirs, func(i, j int) bool { return len(dirs[i].norm) > len(dirs[j].norm) })

	items := []provider.Usage{}
	for _, un := range nodes {
		agent := nodeAgent(un.n)
		add := func(u provider.Usage) {
			u.Mid, u.Sub = qualify(un.prov, u.Mid), qualify(un.prov, u.Sub)
			u.Session, u.Agent, u.Depth = un.n.ID, agent, un.depth
			items = append(items, u)
		}
		for _, u := range un.us {
			if u.Kind != provider.UsageSkillDir {
				add(u)
			}
		}
		for _, op := range un.ops {
			p := provider.NormPath(op.Path)
			for _, d := range dirs {
				rel, ok := strings.CutPrefix(p, strings.TrimSuffix(d.norm, "/")+"/")
				if !ok || rel == "" {
					continue
				}
				if orig := provider.NormPathCase(op.Path); len(orig) == len(p) {
					rel = orig[len(orig)-len(rel):] // the file's own case
				}
				add(provider.Usage{Kind: provider.UsageSkillFile, Name: d.sk.Name, Via: op.Via, Time: op.Time,
					Mid: op.Mid, Err: op.Err, File: rel, Lines: op.Lines, Detail: op.Tool + ": " + op.Path})
				break
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Time < items[j].Time })
	return items, skills
}

// usageNodes reads what every session of the tree under root recorded:
// one batch per provider when it can (UsageBatcher), else per session.
func (s *server) usageNodes(root *provider.SessionNode) []usageNode {
	var nodes []usageNode
	var raws []string
	var walk func(n *provider.SessionNode, depth int)
	walk = func(n *provider.SessionNode, depth int) {
		if p, raw := s.route(n.ID); p != nil {
			nodes = append(nodes, usageNode{n: n, prov: p.Name(), depth: depth})
			raws = append(raws, raw)
		}
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(root, 0)
	batches := map[string]map[string]provider.UsageData{}
	for i := range nodes {
		p, _ := s.route(nodes[i].n.ID)
		if p.Available() != nil {
			continue
		}
		var d provider.UsageData
		if b, ok := p.(provider.UsageBatcher); ok {
			batch, done := batches[p.Name()]
			if !done {
				var mine []string
				for j := range nodes {
					if nodes[j].prov == p.Name() {
						mine = append(mine, raws[j])
					}
				}
				batch = b.UsageBatch(mine)
				batches[p.Name()] = batch
			}
			d = batch[raws[i]]
		} else {
			if sp, ok := p.(provider.SegmentProvider); ok {
				d.Segs, _ = sp.SessionSegments(raws[i])
			}
			if up, ok := p.(provider.UsageProvider); ok {
				d.Extra, _ = up.SessionUsage(raws[i])
			}
		}
		nodes[i].us = append(provider.SegUsage(d.Segs), d.Extra...)
		nodes[i].ops = provider.SegFileOps(d.Segs)
	}
	return nodes
}

// skillFiles lists the files under dir, relative with forward slashes,
// skipping hidden entries; nil when dir is empty or cannot be read.
func skillFiles(dir string) []string {
	if dir == "" {
		return nil
	}
	var out []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p != dir && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if len(out) >= skillFilesMax {
			return filepath.SkipAll
		}
		if rel, err := filepath.Rel(dir, p); err == nil {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// nodeAgent names a session for a usage entry: its agent type, else its title.
func nodeAgent(n *provider.SessionNode) string {
	if a, ok := n.Agent.(string); ok && a != "" {
		return a
	}
	return n.Title
}
