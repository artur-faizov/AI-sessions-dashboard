package dashboard

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
)

const taggedLaunch = `{"session":"claude:` + launchID + `","task":"queue/project/7","title":"Generate","role":"Reviewer"}`

func writeTasks(t *testing.T, s *server, rows ...string) {
	t.Helper()
	s.tasksPath = filepath.Join(filepath.Dir(s.linksPath), "session-tasks.json")
	if err := os.WriteFile(s.tasksPath, []byte(`{"version":1,"tasks":[`+strings.Join(rows, ",")+`]}`), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSessionTasksTreeAndDetail(t *testing.T) {
	s, parent, child := linkTestServer(t)
	writeLinkTestFile(t, s, `{"version":1,"links":[`+launchLink+`]}`)
	writeTasks(t, s, taggedLaunch, taggedLaunch,
		`{"session":"claude:`+otherID+`","task":"queue/project/7"}`,
		`{"session":"claude:`+nativeID+`","task":"queue/project/7","role":"Researcher"}`)
	srv := httptest.NewServer(s)
	defer srv.Close()
	_, raw := httpGetRaw(t, srv.URL+"/api/tree")
	var roots []*provider.SessionNode
	if err := json.Unmarshal([]byte(raw), &roots); err != nil {
		t.Fatal(err)
	}
	if len(roots) != 2 || roots[0].Task != "queue/project/7" || roots[1].Task != roots[0].Task || roots[1].TaskTitle != "Generate" || roots[1].Role != "" {
		t.Fatalf("expected shared task id and only the linked root to inherit a title: %s", raw)
	}
	n, path := findNode(roots, "claude:"+launchID, nil)
	if n == nil || n.Task != roots[1].Task || n.Role != "Reviewer" || n.Dir == roots[1].Dir || len(path) != 2 || n.Children[0].Role != "Researcher" {
		t.Fatalf("lost linkage or role: %s", raw)
	}
	if roots[0].Subtree.In != 16 || roots[1].Subtree.In != 15 || roots[1].ByModel["a"].In != 11 || parent.Task != "" || child.Task != "" {
		t.Fatalf("changed accounting or provider data: %s", raw)
	}
	_, detail := httpGetRaw(t, srv.URL+"/api/session/codex:"+threadID)
	if !strings.Contains(detail, `"taskTitle":"Generate"`) || !strings.Contains(detail, `"role":"Reviewer"`) {
		t.Fatalf("missing task fields in cached session: %s", detail)
	}
}

func TestSessionTasksRootSelection(t *testing.T) {
	s, _, _ := linkTestServer(t)
	writeLinkTestFile(t, s, `{"version":1,"links":[`+launchLink+`]}`)
	other := `{"session":"codex:` + taskID + `","task":"queue/Project/7","role":"Owner"}`
	for _, tc := range []struct {
		name                          string
		records                       []string
		wantTask, wantTitle, wantRole string
	}{
		{"case sensitive", []string{other}, "", "", ""},
		{"root wins", []string{other, strings.Replace(other, taskID, threadID, 1)}, "queue/Project/7", "", "Owner"},
		{"title conflict", []string{`{"session":"codex:` + taskID + `","task":"queue/project/7","title":"Different"}`}, "queue/project/7", "", ""},
	} {
		writeTasks(t, s, append(tc.records, taggedLaunch)...)
		roots, err := s.mergedTree(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		n := roots[1]
		if n.Task != tc.wantTask || n.TaskTitle != tc.wantTitle || n.Role != tc.wantRole || n.Children[0].Children[0].Role != "Reviewer" {
			t.Errorf("%s: %+v", tc.name, n)
		}
	}
}

func TestSessionTasksIgnoredRowsPreserveUntaggedTree(t *testing.T) {
	s, _, child := linkTestServer(t)
	// Even imported node metadata cannot opt users in.
	child.Task = "from archive"
	srv := httptest.NewServer(s)
	defer srv.Close()
	_, original := httpGetRaw(t, srv.URL+"/api/tree")
	if strings.Contains(original, `"task`) || strings.Contains(original, `"role"`) {
		t.Fatal(original)
	}
	row := func(old, new string) string { return strings.Replace(taggedLaunch, old, new, 1) }
	for _, records := range [][]string{
		{taggedLaunch, row("Generate", "Changed"), taggedLaunch},
		{taggedLaunch, row("queue/project/7", "queue/project/8")},
		{row("claude:", ""), row("claude:", "folder:"), row(launchID, "not-a-uuid"), row(launchID, threadID)},
		{row("Generate", ""), row("Reviewer", "bad\\u0000role"), row("queue/project/7", " "), row("Generate", " title")},
		{row("Generate", strings.Repeat("😊", 201)), row("Reviewer", strings.Repeat("a", 81)), row("queue/project/7", strings.Repeat("x", 201))},
		{row(`"Generate"`, "null"), row(`"Reviewer"`, "123"), row(`"title"`, `"unknown"`), "null"},
	} {
		writeTasks(t, s, records...)
		s.bumpCfg()
		if _, got := httpGetRaw(t, srv.URL+"/api/tree"); got != original {
			t.Errorf("unexpected task from %v", records)
		}
	}
	writeTasks(t, s, "null", row("Generate", strings.Repeat("😊", 200)))
	if tags := readSessionTasks(s.tasksPath); len(tags) != 1 {
		t.Fatal("malformed sibling hid valid row at Unicode limit")
	}
}

func TestSessionTasksPath(t *testing.T) {
	dir := t.TempDir()
	const env = "AI_SESSIONS_TASKS_FILE"
	custom := filepath.Join(dir, "custom.json")
	t.Setenv(env, custom)
	if sessionTasksPath("") != custom {
		t.Fatal("absolute override ignored")
	}
	if err := os.Unsetenv(env); err != nil {
		t.Fatal(err)
	}
	if sessionTasksPath(filepath.Join(dir, "settings.json")) != filepath.Join(dir, "session-tasks.json") {
		t.Fatal("default task path")
	}
}
