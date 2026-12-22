package provider

import (
	"strings"
	"testing"
)

func TestSegUsage(t *testing.T) {
	segs := []Seg{
		{Kind: SegSub, Start: 1, Name: "seaf", Sub: "a1", Mid: "m1"},
		{Kind: SegTool, Start: 2, Name: "Skill", Input: `{"skill": "2gis-access"}`},
		{Kind: SegTool, Start: 3, Name: "skill", Input: `{"name": "openspec"}`}, // opencode
		{Kind: SegTool, Start: 4, Name: "Read", Input: `{"file_path": "C:\\Users\\u\\.claude\\skills\\go-codemap\\SKILL.md"}`},
		{Kind: SegTool, Start: 5, Name: "exec_command", Input: `sed -n '1,200p' /home/u/.codex/skills/team-projects/SKILL.md`},
		{Kind: SegTool, Start: 5, Name: "exec_command", Input: `cat ~/.codex/skills/x/SKILL.md`},    // ~ depends on HOME: not counted
		{Kind: SegTool, Start: 6, Name: "Write", Input: `{"file_path": "/x/skills/mine/SKILL.md"}`}, // writing one is not using it
		{Kind: SegTool, Start: 7, Name: "Bash", Input: `grep -r foo skills/other/SKILL.md`},         // nor searching it
		{Kind: SegTool, Start: 8, Name: "Bash", Input: `ls`},
		{Kind: SegHuman, Start: 9, Name: "AskUserQuestion"},
	}
	got := SegUsage(segs)
	want := []struct{ kind, name, via string }{
		{UsageAgent, "seaf", ""},
		{UsageSkill, "2gis-access", "tool"},
		{UsageSkill, "openspec", "tool"},
		{UsageSkill, "go-codemap", "read"},
		{UsageSkill, "team-projects", "shell"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if g := got[i]; g.Kind != w.kind || g.Name != w.name || g.Via != w.via {
			t.Errorf("entry %d = %+v, want %v", i, g, w)
		}
	}
	if got[0].Sub != "a1" || got[0].Mid != "m1" {
		t.Errorf("agent entry must keep its subagent and call: %+v", got[0])
	}
}

func TestSegFileOps(t *testing.T) {
	segs := []Seg{
		{Kind: SegTool, Start: 1, Name: "Read", Input: ToolInput(map[string]any{"file_path": "/s/task/layers/model.md"})},
		{Kind: SegTool, Start: 2, Name: "Read", Input: ToolInput(map[string]any{"file_path": "/s/task/a.md", "offset": 10.0, "limit": 50.0})},
		{Kind: SegTool, Start: 3, Name: "Read", Input: ToolInput(map[string]any{"file_path": "rel/path.md"})}, // relative: skipped
		{Kind: SegTool, Start: 4, Name: "Grep", Input: ToolInput(map[string]any{"pattern": "kafka", "path": "/s/task/layers"})},
		{Kind: SegTool, Start: 5, Name: "Glob", Input: ToolInput(map[string]any{"pattern": "/s/task/**/*.md"})},
		{Kind: SegTool, Start: 6, Name: "Grep", Input: ToolInput(map[string]any{"pattern": "x"})}, // no path: cwd, skipped
		{Kind: SegTool, Start: 7, Name: "Bash", Input: `cat '/s/task/b.md' "$HOME/x.md" ~/y.md rel.md && head -n 5 /s/task/c.md | wc -l`},
		{Kind: SegTool, Start: 8, Name: "Bash", Input: `cd /s/task && cat d.md`}, // relative after cd: skipped
	}
	got := SegFileOps(segs)
	want := []struct{ path, via, lines string }{
		{"/s/task/layers/model.md", "read", ""},
		{"/s/task/a.md", "read", "10-59"},
		{"/s/task/layers", "search", ""},
		{"/s/task/", "search", ""},
		{"/s/task/b.md", "shell", ""},
		{"/s/task/c.md", "shell", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d ops, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if g := got[i]; g.Path != w.path || g.Via != w.via || g.Lines != w.lines {
			t.Errorf("op %d = %+v, want %v", i, g, w)
		}
	}
}

func TestNormPath(t *testing.T) {
	same := [][]string{
		{`\\wsl.localhost\Ubuntu\home\artur\x\SKILL.md`, `/home/artur/x/SKILL.md`, `//wsl$/Ubuntu/home/artur/x/./SKILL.md`},
		{`C:\Users\R2\.claude\skills\a\b.md`, `/mnt/c/Users/R2/.claude/skills/a/b.md`, `c:/users/r2/.claude/skills/a//b.md`},
	}
	for _, g := range same {
		for _, p := range g[1:] {
			if NormPath(p) != NormPath(g[0]) {
				t.Errorf("NormPath(%q) = %q, want %q", p, NormPath(p), NormPath(g[0]))
			}
		}
	}
	if NormPath("/Home/x") == NormPath("/home/x") {
		t.Error("POSIX paths keep their case")
	}
}

// Writing a file whose text names a SKILL.md, editing one, or redirecting
// into one is not reading it.
func TestShellWritesAreNotReads(t *testing.T) {
	segs := []Seg{
		{Kind: SegTool, Start: 1, Name: "Bash", Input: "cat > /x/usage_test.go <<'EOF'\n\tInput: `{\"file_path\": \"C:\\\\Users\\\\u\\\\.claude\\\\skills\\\\go-codemap\\\\SKILL.md\"}`\n\tcat /s/skills/a/SKILL.md\nEOF\ngo test ./..."},
		{Kind: SegTool, Start: 2, Name: "Bash", Input: `sed -i 's/a/b/' /s/skills/b/SKILL.md`},
		{Kind: SegTool, Start: 3, Name: "Bash", Input: `cat /s/skills/c/SKILL.md > /tmp/copy.md 2>/dev/null`},
		{Kind: SegTool, Start: 4, Name: "Bash", Input: `echo x >> /s/skills/d/SKILL.md`},
	}
	got := SegUsage(segs)
	if len(got) != 1 || got[0].Name != "c" || got[0].Via != "shell" {
		t.Fatalf("only cat of skill c is a read: %+v", got)
	}
	ops := SegFileOps(segs)
	if len(ops) != 1 || ops[0].Path != "/s/skills/c/SKILL.md" {
		t.Fatalf("ops: %+v", ops)
	}
}

func TestShellReadsParsing(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`echo "x; cat /a/SKILL.md"`, ""},                                     // inside quotes: not a command
		{`cat /a/one.md 2>&1 | head -5`, "/a/one.md"},                         // 2>&1 does not split
		{`wsl -e cat /home/u/x.md`, "/home/u/x.md"},                           // wsl wrapper
		{`wsl -d Ubuntu -e bash -lc 'cd /x && head -n 3 /s/y.md'`, "/s/y.md"}, // bash -c script
		{`wsl -e bash -c 'grep -n go /mnt/c/s/SKILL.md'`, ""},                 // grep is a search, not a read
		{`FOO=1 sed -n 1,5p /s/z.md`, "/s/z.md"},                              // env prefix
		{`cat > /s/out.md`, ""},                                               // redirect target
	}
	for _, c := range cases {
		got := strings.Join(shellReads(c.in, 0), ",")
		if got != c.want {
			t.Errorf("shellReads(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
