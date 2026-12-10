package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClipNilAndShortString(t *testing.T) {
	if s, cut := Clip(nil); s != "" || cut {
		t.Fatalf("nil: %q %v", s, cut)
	}
	if s, cut := Clip("abc"); s != "abc" || cut {
		t.Fatalf("short: %q %v", s, cut)
	}
}

func TestClipTruncatesAtTriggerMaxRunes(t *testing.T) {
	s, cut := Clip(strings.Repeat("ж", TriggerMax+5))
	if !cut || len([]rune(s)) != TriggerMax {
		t.Fatalf("cut=%v len=%d", cut, len([]rune(s)))
	}
}

func TestClipNonStringAsIndentedJSON(t *testing.T) {
	s, cut := Clip(map[string]any{"cmd": "ls <x>"})
	if cut || s != "{\n \"cmd\": \"ls <x>\"\n}" {
		t.Fatalf("got %q cut=%v", s, cut)
	}
}

func TestExpandUser(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	if got := ExpandUser("~"); got != home {
		t.Fatalf("~ -> %q", got)
	}
	if got := ExpandUser("~/a/b.db"); got != filepath.Join(home, "a", "b.db") {
		t.Fatalf("~/a/b.db -> %q", got)
	}
	if got := ExpandUser("/abs/~x"); got != "/abs/~x" {
		t.Fatalf("abs path changed: %q", got)
	}
}

func TestActiveWindowIs15Minutes(t *testing.T) {
	if ActiveWindowMS != 15*60*1000 {
		t.Fatalf("ActiveWindowMS = %d", ActiveWindowMS)
	}
}

func TestActiveDurExcludesHumanWaits(t *testing.T) {
	calls := []CallRec{
		{Time: 1000},
		{Time: 4000, Hu: TrigText},     // waited 3000
		{Time: 5000},                   // agent-driven: not a wait
		{Time: 9000, Hu: TrigApproval}, // waited 4000
	}
	if got := WaitBeforeMS(calls, 0); got != 0 {
		t.Fatalf("first call wait = %d", got)
	}
	if got := ActiveDur(10000, calls); got != 3000 {
		t.Fatalf("ActiveDur = %d", got)
	}
	if got := ActiveDur(2000, calls); got != 0 {
		t.Fatalf("must clamp at 0, got %d", got)
	}
}

func TestAsksInText(t *testing.T) {
	for _, c := range []struct {
		text string
		want bool
	}{
		{"Which ticket should I use?", true},
		{"**Which ticket should I use?**\n1. A\n2. B\n\nPlan once you answer: a long plan.", true},
		{"Pick one (A or B?) please", true},
		{"Done. Tests pass.", false},
		{"Use `a ?: b` here.", false},
		{"```\nx = a ? b : c\n```\nDone.", false},
		{"See https://x.io/p?q=1 for details.", false},
		{"Match `foo?bar` with the regex.", false},
	} {
		if got := AsksInText([]string{c.text}); got != c.want {
			t.Errorf("AsksInText(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}

func TestToolInput(t *testing.T) {
	if got := ToolInput(map[string]any{"command": "ls -la", "description": "list"}); got != "ls -la" {
		t.Fatalf("command: %q", got)
	}
	if got := ToolInput(map[string]any{"file_path": "/a"}); got != "{\n \"file_path\": \"/a\"\n}" {
		t.Fatalf("json: %q", got)
	}
	if got := ToolInput(nil); got != "" {
		t.Fatalf("nil: %q", got)
	}
	if got := []rune(ToolInput(strings.Repeat("x", SegInputMax+10))); len(got) != SegInputMax+1 {
		t.Fatalf("cut: %d", len(got))
	}
}

func TestInputText(t *testing.T) {
	if got := InputText(map[string]any{"command": "ls -la", "description": "list"}); got != "ls -la" {
		t.Fatalf("command: %q", got)
	}
	if got := InputText(map[string]any{"pattern": "auth", "head_limit": 5.0, "path": "/a"}); got != "head_limit: 5\npath: /a\npattern: auth" {
		t.Fatalf("fields: %q", got)
	}
	if got := InputText(nil); got != nil {
		t.Fatalf("nil: %v", got)
	}
}

func TestClipBeatsKeepsWindowAndInFlight(t *testing.T) {
	kid := &SessionNode{Beats: []Beat{{10, 20}, {90, 0}}}
	root := &SessionNode{Beats: []Beat{{10, 20}, {40, 60}, {70, 120}}, Children: []*SessionNode{kid}}
	ClipBeats([]*SessionNode{root}, 50)
	if len(root.Beats) != 2 || root.Beats[0] != (Beat{40, 60}) || root.Beats[1] != (Beat{70, 120}) {
		t.Fatalf("root beats = %v", root.Beats)
	}
	if len(kid.Beats) != 1 || kid.Beats[0] != (Beat{90, 0}) {
		t.Fatalf("kid beats = %v", kid.Beats)
	}
}

func TestWantBeats(t *testing.T) {
	if !WantBeats(&SessionNode{Updated: 100}, 50) || WantBeats(&SessionNode{Updated: 40}, 50) || !WantBeats(&SessionNode{Active: true}, 50) {
		t.Fatal("WantBeats: updated after beatsFrom or active")
	}
}

func TestFileReplacedTellsAppendFromInPlaceRewrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	write := func(flag int, s string) os.FileInfo {
		t.Helper()
		fh, err := os.OpenFile(path, flag|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fh.WriteString(s); err != nil {
			t.Fatal(err)
		}
		fh.Close()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	prev := write(os.O_TRUNC, "{\"title\":\"OLD\"}\n")
	off := prev.Size()
	mark := ReadMark(path, off)
	cur := write(os.O_APPEND, "{\"more\":1}\n")
	if FileReplaced(path, prev, cur, off, mark) {
		t.Fatal("an append must not count as a rewrite")
	}
	cur = write(os.O_TRUNC, "{\"title\":\"NEW AND LONGER\"}\n{\"more\":1}\n")
	if !FileReplaced(path, prev, cur, off, mark) {
		t.Fatal("an in-place rewrite that grew the file must count as a rewrite")
	}
}
