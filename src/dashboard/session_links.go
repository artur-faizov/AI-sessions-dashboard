package dashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/artur-faizov/token-monitor/src/provider"
)

func sessionLinksPath(settings string) string {
	if path, set := os.LookupEnv("AI_SESSIONS_LINKS_FILE"); set {
		if filepath.IsAbs(path) {
			return path
		}
		return ""
	}
	if settings == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(settings), "session-links.json")
}

const maxLinksBytes = 4 << 20

var sessionUUID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

// A launcher can record the exact pair of session ids. Never infer a link
// from a session's directory, title, timestamps or transcript.
func readSessionLinks(path string) map[string]string {
	if path == "" {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxLinksBytes {
		return nil
	}
	data, err := os.ReadFile(path)
	var file struct {
		Version int `json:"version"`
		Links   []struct {
			Parent string `json:"parent"`
			Child  string `json:"child"`
		} `json:"links"`
	}
	if err != nil || len(data) > maxLinksBytes || json.Unmarshal(data, &file) != nil || file.Version != 1 {
		return nil
	}
	parents := make(map[string]string)
	for _, pair := range file.Links {
		p, codex := strings.CutPrefix(pair.Parent, "codex:")
		c, claude := strings.CutPrefix(pair.Child, "claude:")
		if !codex || !claude || !sessionUUID.MatchString(p) || !sessionUUID.MatchString(c) {
			continue
		}
		if old, ok := parents[pair.Child]; ok && old != pair.Parent {
			parents[pair.Child] = "" // ambiguous, even if only one parent is loaded
		} else {
			parents[pair.Child] = pair.Parent
		}
	}
	return parents
}

// Only a Claude root can move, and only to a Codex node. Provider-native
// subtrees thus stay intact and no links can form a cycle.
func nestLinkedSessions(roots []*provider.SessionNode, links map[string]string) []*provider.SessionNode {
	if len(links) == 0 {
		return roots
	}
	targets := map[string][]*provider.SessionNode{}
	for _, root := range roots {
		if parent := links[root.ID]; parent != "" && root.Parent == nil && root.Agent == nil {
			targets[parent] = nil
		}
	}
	if len(targets) == 0 {
		return roots
	}
	var index func(*provider.SessionNode, []*provider.SessionNode)
	index = func(n *provider.SessionNode, ancestors []*provider.SessionNode) {
		if n.Prov != "codex" || n.Subtree == nil {
			return // only native Codex paths with complete accounting data
		}
		path := append(ancestors, n)
		if _, wanted := targets[n.ID]; wanted {
			targets[n.ID] = slices.Clone(path)
		}
		for _, kid := range n.Children {
			index(kid, path)
		}
	}
	for _, root := range roots {
		index(root, nil)
	}

	// qualifiedTree copies the nodes but shares the aggregate pointers and
	// maps with the provider. Clone them once per changed ancestor. Each
	// child's totals already include all its own native descendants.
	copied := map[*provider.SessionNode]bool{}
	kept := slices.DeleteFunc(roots, func(child *provider.SessionNode) bool {
		path := targets[links[child.ID]]
		if len(path) == 0 || child.Subtree == nil || child.Parent != nil || child.Agent != nil {
			return false
		}
		parent := path[len(path)-1]
		child.Parent = parent.ID
		parent.Children = append(parent.Children, child)
		for _, n := range path {
			if !copied[n] {
				sums := *n.Subtree
				n.Subtree = &sums
				byModel := make(map[string]*provider.SubtreeSums)
				provider.ByModelMerge(byModel, n.ByModel)
				n.ByModel = byModel
				copied[n] = true
			}
			n.Subtree.Add(*child.Subtree)
			provider.ByModelMerge(n.ByModel, child.ByModel)
		}
		return true
	})
	for n := range copied {
		provider.SortNodes(n.Children)
	}
	return kept
}
