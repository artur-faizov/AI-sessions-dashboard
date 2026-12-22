package dashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// usageFake adds segments and recorded hooks to a fakeProvider.
type usageFake struct{ *fakeProvider }

func (usageFake) SessionSegments(sid string) ([]provider.Seg, error) {
	if sid == "s1" {
		return []provider.Seg{{Kind: provider.SegSub, Start: 30, Name: "explore", Mid: "m1", Sub: "kid"}}, nil
	}
	return []provider.Seg{{Kind: provider.SegTool, Start: 20, Name: "Skill", Input: `{"skill":"docs"}`}}, nil
}

func (usageFake) SessionUsage(sid string) ([]provider.Usage, error) {
	if sid == "s1" {
		return []provider.Usage{{Kind: provider.UsageHook, Name: "Stop", Time: 10}}, nil
	}
	return nil, nil
}

func TestAPIUsageWalksSubagents(t *testing.T) {
	a, b, _ := mergedFixture()
	srv := apiServerWith(t, []provider.Provider{usageFake{a}, b})
	r, err := http.Get(srv.URL + "/api/usage/alpha:s1")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var body struct{ Items []provider.Usage }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.StatusCode != 200 {
		t.Fatalf("status %d, err %v", r.StatusCode, err)
	}
	got := body.Items
	if len(got) != 3 {
		t.Fatalf("want 3 entries, got %+v", got)
	}
	// time order across the session and its subagent
	if got[0].Kind != "hook" || got[1].Kind != "skill" || got[2].Kind != "agent" {
		t.Fatalf("order: %+v", got)
	}
	if got[1].Session != "alpha:kid" || got[1].Depth != 1 || got[1].Agent != "alpha kid" {
		t.Errorf("subagent entry: %+v", got[1])
	}
	if got[2].Session != "alpha:s1" || got[2].Depth != 0 || got[2].Sub != "alpha:kid" || got[2].Mid != "alpha:m1" {
		t.Errorf("launch entry must carry qualified ids: %+v", got[2])
	}
	if status, _ := httpGet(t, srv.URL+"/api/usage/alpha:nope"); status != http.StatusNotFound {
		t.Errorf("unknown session: %d", status)
	}
}

// skillFake: the root loads a skill, its subagent reads parts of it.
type skillFake struct {
	*fakeProvider
	dir string
}

func (f skillFake) SessionSegments(sid string) ([]provider.Seg, error) {
	if sid == "s1" {
		return nil, nil
	}
	return []provider.Seg{
		{Kind: provider.SegTool, Start: 20, Name: "Read", Input: provider.ToolInput(map[string]any{"file_path": filepath.Join(f.dir, "layers", "model.md")})},
		{Kind: provider.SegTool, Start: 21, Name: "Grep", Input: provider.ToolInput(map[string]any{"pattern": "x", "path": f.dir})}, // the dir itself: no file
		{Kind: provider.SegTool, Start: 22, Name: "Read", Input: provider.ToolInput(map[string]any{"file_path": filepath.Join(filepath.Dir(f.dir), "other.md")})},
	}, nil
}

func (f skillFake) SessionUsage(sid string) ([]provider.Usage, error) {
	if sid == "s1" {
		return []provider.Usage{{Kind: provider.UsageSkillDir, Name: "dev:task", Detail: f.dir, Local: f.dir, Time: 10}}, nil
	}
	return nil, nil
}

func TestAPIUsageSkillFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "task")
	for _, f := range []string{"SKILL.md", "layers/model.md", "layers/usecases.md", ".git/x"} {
		p := filepath.Join(dir, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	a, b, _ := mergedFixture()
	srv := apiServerWith(t, []provider.Provider{skillFake{a, dir}, b})
	r, err := http.Get(srv.URL + "/api/usage/alpha:s1")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var body struct {
		Items  []provider.Usage
		Skills []UsageSkill
	}
	json.NewDecoder(r.Body).Decode(&body)
	if len(body.Items) != 1 {
		t.Fatalf("only the read inside the skill dir counts, the dir entry is not listed: %+v", body.Items)
	}
	u := body.Items[0]
	if u.Kind != provider.UsageSkillFile || u.Name != "dev:task" || u.File != "layers/model.md" || u.Session != "alpha:kid" || u.Via != "read" {
		t.Errorf("skill file entry: %+v", u)
	}
	if len(body.Skills) != 1 || strings.Join(body.Skills[0].Files, ",") != "SKILL.md,layers/model.md,layers/usecases.md" {
		t.Errorf("skills: %+v", body.Skills)
	}
}
