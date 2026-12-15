package dashboard

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
)

const (
	threadID   = "11111111-1111-4111-8111-111111111111"
	taskID     = "22222222-2222-4222-8222-222222222222"
	launchID   = "33333333-3333-4333-8333-333333333333"
	otherID    = "44444444-4444-4444-8444-444444444444"
	nativeID   = "55555555-5555-4555-8555-555555555555"
	launchLink = `{"parent":"codex:` + taskID + `","child":"claude:` + launchID + `"}`
)

func linkTestServer(t *testing.T) (*server, *provider.SessionNode, *provider.SessionNode) {
	t.Helper()
	node := func(id, model string, tokens int64, kids ...*provider.SessionNode) *provider.SessionNode {
		for _, child := range kids {
			child.Parent = id
		}
		return &provider.SessionNode{
			ID: id, Children: kids, In: tokens, Dir: "/same", Title: "same",
			ByModel: map[string]*provider.SubtreeSums{model: {In: tokens}},
		}
	}
	parent := node(threadID, "a", 1, node(taskID, "a", 2))
	child := node(launchID, "b", 4, node(nativeID, "a", 8))
	child.Dir = "/separate-worktree"
	child.State = provider.StateBusy
	other := node(otherID, "b", 16)
	for _, n := range []*provider.SessionNode{parent, child, other} {
		provider.FillSubtree(n, nil)
	}
	codex, claude := newLenient("codex", "/codex"), newLenient("claude", "/claude")
	codex.tree = []*provider.SessionNode{parent}
	claude.tree = []*provider.SessionNode{child, other}
	s := newServer(false, []provider.Provider{claude, codex})
	s.linksPath = filepath.Join(t.TempDir(), "session-links.json")
	return s, parent, child
}

func writeLinkTestFile(t *testing.T, s *server, contents string) {
	t.Helper()
	if err := os.WriteFile(s.linksPath, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSessionLinksTreeAndPath(t *testing.T) {
	s, parent, child := linkTestServer(t)
	// Re-registering a child is idempotent. A native subagent cannot be moved.
	writeLinkTestFile(t, s, `{"version":1,"links":[`+launchLink+","+launchLink+","+strings.Replace(launchLink, launchID, nativeID, 1)+`]}`)
	srv := httptest.NewServer(s)
	defer srv.Close()
	for i := range 2 {
		s.bumpCfg() // force a new build, then use its cached snapshot for /api/session
		_, raw := httpGetRaw(t, srv.URL+"/api/tree")
		var roots []*provider.SessionNode
		if err := json.Unmarshal([]byte(raw), &roots); err != nil {
			t.Fatal(err)
		}
		if len(roots) != 2 || roots[0].ID != "claude:"+otherID || roots[1].ID != "codex:"+threadID {
			t.Fatalf("build %d: unrelated or duplicate roots: %s", i, raw)
		}
		root := roots[1]
		p := root.Children[0]
		if root.In != 1 || p.In != 2 || root.Subtree.In != 15 || p.Subtree.In != 14 || root.ByModel["a"].In != 11 || p.ByModel["a"].In != 10 || p.ByModel["b"].In != 4 {
			t.Fatalf("build %d: wrong roll-up: %s", i, raw)
		}
		if len(p.Children) != 1 || p.Children[0].Parent != p.ID || p.Children[0].ID != "claude:"+launchID || p.Children[0].State != provider.StateBusy || p.Children[0].Dir != child.Dir {
			t.Fatalf("linked child: %s", raw)
		}
		_, response := httpGetRaw(t, srv.URL+"/api/session/claude:"+nativeID)
		var detail struct {
			Path    []string
			Session provider.SessionNode
		}
		if err := json.Unmarshal([]byte(response), &detail); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(detail.Path, []string{root.ID, p.ID, "claude:" + launchID}) || detail.Session.Parent != "claude:"+launchID {
			t.Fatalf("wrong native session path: %s", response)
		}
	}
	if parent.ByModel["a"].In != 3 || parent.Subtree.In != 3 || len(parent.Children[0].Children) != 0 || child.Parent != nil {
		t.Fatal("mutated provider cache")
	}
}

func TestSessionLinksIgnoreUnusableRecords(t *testing.T) {
	s, _, _ := linkTestServer(t)
	tree := func() string {
		nodes, err := s.mergedTree(time.Now().UnixMilli(), 0)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(nodes)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	original := tree()
	valid := `{"version":1,"links":[` + launchLink + `]}`
	conflict := strings.Replace(launchLink, taskID, otherID, 1)
	for name, data := range map[string]string{
		"invalid":        "{",
		"unsupported":    strings.Replace(valid, "version\":1", "version\":2", 1),
		"bare":           strings.Replace(valid, "codex:", "", 1),
		"wrong provider": strings.Replace(valid, "codex:", "claude:", 1),
		"missing child":  strings.Replace(valid, launchID, threadID, 1),
		"missing parent": strings.Replace(valid, taskID, otherID, 1),
		"conflict":       `{"version":1,"links":[` + launchLink + "," + conflict + "," + launchLink + `]}`,
		"too large":      valid + strings.Repeat(" ", maxMetadataBytes),
	} {
		writeLinkTestFile(t, s, data)
		if tree() != original {
			t.Errorf("%s changed the tree", name)
		}
	}
	writeLinkTestFile(t, s, valid)
	if tree() == original {
		t.Fatal("link file not reloaded")
	}
	for _, prov := range []string{"codex", "claude"} {
		s.setEnabled(prov, false)
		withLinks := tree()
		path := s.linksPath
		s.linksPath = ""
		if tree() != withLinks {
			t.Errorf("link with %s disabled", prov)
		}
		s.linksPath = path
		s.setEnabled(prov, true)
	}
}

func TestSessionLinksPath(t *testing.T) {
	const env = "AI_SESSIONS_LINKS_FILE"
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	t.Setenv(env, "relative")
	if sessionLinksPath(settings) != "" {
		t.Fatal("relative override must not load a local project file")
	}
	override := filepath.Join(dir, "custom.json")
	t.Setenv(env, override)
	if sessionLinksPath("") != override {
		t.Fatal("absolute override ignored")
	}
	if err := os.Unsetenv(env); err != nil {
		t.Fatal(err)
	}
	if sessionLinksPath("") != "" || sessionLinksPath(settings) != filepath.Join(dir, "session-links.json") {
		t.Fatal("wrong default path")
	}
}

func TestSessionLinksSkipIncompleteAccounting(t *testing.T) {
	for _, missing := range []string{threadID, taskID, launchID} {
		s, parent, child := linkTestServer(t)
		writeLinkTestFile(t, s, `{"version":1,"links":[`+launchLink+`]}`)
		for _, n := range []*provider.SessionNode{parent, parent.Children[0], child} {
			if n.ID == missing {
				n.Subtree = nil
			}
		}
		if roots, err := s.mergedTree(time.Now().UnixMilli(), 0); err != nil || len(roots) != 3 {
			t.Fatalf("missing totals for %s: %v, %v", missing, roots, err)
		}
	}
}
