package claude

import (
	"strings"
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
)

func TestClaudeUsage(t *testing.T) {
	lines := []string{
		// a skill typed as a slash command: the command, then its expansion
		`{"type":"user","timestamp":"2026-11-23T07:10:14.000Z","message":{"role":"user","content":"<command-message>go-codemap</command-message>\n<command-name>/go-codemap</command-name>\n<command-args>draw it</command-args>"}}`,
		`{"type":"attachment","timestamp":"2026-11-23T07:10:14.100Z","attachment":{"type":"environment"}}`,
		`{"type":"user","isMeta":true,"timestamp":"2026-11-23T07:10:14.200Z","message":{"role":"user","content":[{"type":"text","text":"Base directory for this skill: C:\\Users\\u\\.claude\\skills\\go-codemap\n\n# go-codemap"}]}}`,
		// a built-in command: no expansion follows, not a skill
		`{"type":"user","timestamp":"2026-11-23T07:11:00.000Z","message":{"role":"user","content":"<command-name>/model</command-name>"}}`,
		`{"type":"user","timestamp":"2026-11-23T07:11:00.100Z","message":{"role":"user","content":"<local-command-stdout>Kept model</local-command-stdout>"}}`,
		// a hook: its progress line and its result for the same tool call count once
		`{"type":"progress","timestamp":"2026-11-23T07:12:00.000Z","data":{"type":"hook_progress","hookEvent":"PreToolUse","hookName":"PreToolUse:Bash","command":"guard.sh","toolUseID":"t1"}}`,
		`{"type":"attachment","timestamp":"2026-11-23T07:12:00.100Z","attachment":{"type":"hook_blocking_error","hookName":"PreToolUse:Bash","hookEvent":"PreToolUse","toolUseID":"t1","blockingError":{"blockingError":"no rebase","command":"guard.sh"}}}`,
		// a hook known only from its progress line
		`{"type":"progress","timestamp":"2026-11-23T07:13:00.000Z","data":{"type":"hook_progress","hookEvent":"PostToolUse","hookName":"PostToolUse:Edit","command":"fmt.sh","toolUseID":"t2"}}`,
		// stop hooks
		`{"type":"system","subtype":"stop_hook_summary","timestamp":"2026-11-23T07:14:00.000Z","hookCount":1,"hookInfos":[{"command":"\"C:/hooks/notify.exe\" --done"}],"hookErrors":[],"preventedContinuation":false}`,
	}
	got := claudeUsageOf([]byte(strings.Join(lines, "\n")))
	want := []struct{ kind, name, via string }{
		{provider.UsageSkill, "go-codemap", "slash"},
		{provider.UsageSkillDir, "go-codemap", ""},
		{provider.UsageHook, "PreToolUse:Bash", "PreToolUse"},
		{provider.UsageHook, "Stop: notify.exe", "Stop"},
		{provider.UsageHook, "PostToolUse:Edit", "PostToolUse"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if g := got[i]; g.Kind != w.kind || g.Name != w.name || g.Via != w.via {
			t.Errorf("entry %d = %+v, want %v", i, g, w)
		}
	}
	if got[0].Detail != "draw it" {
		t.Errorf("slash skill keeps its args: %q", got[0].Detail)
	}
	if !got[2].Err || !strings.Contains(got[2].Detail, "no rebase") {
		t.Errorf("a blocking hook is an error with its message: %+v", got[2])
	}
}

func TestClaudeUsageSkillToolDir(t *testing.T) {
	lines := []string{
		`{"type":"assistant","timestamp":"2026-11-23T08:00:00.000Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Skill","input":{"skill":"dev:task"}}]}}`,
		`{"type":"user","timestamp":"2026-11-23T08:00:00.100Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"Launching skill: dev:task"}]}}`,
		`{"type":"user","isMeta":true,"timestamp":"2026-11-23T08:00:00.200Z","message":{"role":"user","content":[{"type":"text","text":"Base directory for this skill: /home/u/.claude/plugins/cache/m/dev/1.2.0/skills/task\n\n# task"}]}}`,
	}
	got := claudeUsageOf([]byte(strings.Join(lines, "\n")))
	if len(got) != 1 || got[0].Kind != provider.UsageSkillDir || got[0].Name != "dev:task" || got[0].Detail != "/home/u/.claude/plugins/cache/m/dev/1.2.0/skills/task" {
		t.Fatalf("a skill tool load names its directory under the skill's name: %+v", got)
	}
}
