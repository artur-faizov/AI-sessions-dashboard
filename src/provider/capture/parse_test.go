package capture

import (
	"strings"
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// opencodeSystem is a synthetic system prompt in the shape opencode 2.5
// sends: base sections, the skills block, an instruction file with
// headings of its own, the date and the environment block.
const opencodeSystem = `You are a test agent.

# Harness
Harness rules.
` + "```" + `
# not a heading inside a fence
` + "```" + `
# Code Mode
Run code.

## Code Mode tools
- thing

Skills provide specialized instructions.
Use the skill tool to load a skill.
<available_skills>
  <skill><name>demo</name></skill>
</available_skills>

Instructions from: /home/u/project/AGENTS.md
# Project rules
Be nice.

Instructions from: /home/u/.config/opencode/AGENTS.md
# Global rules
Be brief.

Today's date: Fri Dec 11 2026

Here is some useful information about the environment you are running in:
<env>
  Working directory: /home/u/project
</env>
When you create a worktree, say so.`

func kindsLabels(items []provider.ContextItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Kind+"|"+it.Label)
	}
	return out
}

func TestSplitSystem(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want []string
	}{
		{"opencode", opencodeSystem, []string{
			"system|You are a test agent.",
			"system|Harness",
			"system|Code Mode",
			"skills|",
			"instructions|/home/u/project/AGENTS.md",
			"instructions|/home/u/.config/opencode/AGENTS.md",
			"reminders|date",
			"reminders|env",
			"system|When you create a worktree, say so.",
		}},
		{"unknown shape stays one item", "just some text\nmore", []string{"system|just some text"}},
		{"empty", "  \n\n", nil},
		{"long first line is clipped", strings.Repeat("x", 80), []string{"system|" + strings.Repeat("x", 60) + "…"}},
		{"crlf", "# A\r\na\r\n# B\r\nb", []string{"system|A", "system|B"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := kindsLabels(SplitSystem(tc.text))
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
	items := SplitSystem(opencodeSystem)
	if !strings.HasPrefix(items[3].Text, "Skills provide") || !strings.HasSuffix(items[3].Text, "</available_skills>") {
		t.Fatalf("skills keep their intro: %q", items[3].Text)
	}
	if !strings.Contains(items[1].Text, "not a heading inside a fence") {
		t.Fatalf("a fenced # line is no heading: %q", items[1].Text)
	}
	if !strings.Contains(items[2].Text, "## Code Mode tools") {
		t.Fatalf("subsections stay in their section: %q", items[2].Text)
	}
	if !strings.Contains(items[4].Text, "Be nice.") || strings.Contains(items[4].Text, "Global") {
		t.Fatalf("an instruction file runs to the next one: %q", items[4].Text)
	}
	if !strings.HasPrefix(items[7].Text, "Here is some useful") {
		t.Fatalf("env keeps its intro: %q", items[7].Text)
	}
	for _, it := range items {
		if it.Est != provider.EstText || it.Tokens != provider.EstTokens(it.Text) {
			t.Fatalf("tokens are estimated from the text: %+v", it)
		}
	}
}

func TestParseFormats(t *testing.T) {
	for _, tc := range []struct {
		name, path, body, format string
		want                     []string
	}{
		{"chat completions", "/v1/chat/completions", `{"model":"m","stream":true,
			"messages":[{"role":"system","content":"intro\n# Rules\nbe good"},
				{"role":"user","content":[{"type":"text","text":"hi"}]},
				{"role":"assistant","content":"hello"},{"role":"user","content":"later"}],
			"tools":[{"type":"function","function":{"name":"read","description":"Read a file","parameters":{"type":"object"}}},
				{"type":"function","function":{"name":"github_search","parameters":{}}},
				{"type":"function","function":{"name":"mcp__x__y","parameters":{}}}]}`,
			FormatChat, []string{"system|intro", "system|Rules", "user|", "tools|read", "mcp|github_search", "mcp|mcp__x__y"}},
		{"anthropic messages", "/v1/messages", `{"model":"m","max_tokens":10,
			"system":[{"type":"text","text":"You are Claude."},{"type":"text","text":"# Tone\nshort"}],
			"messages":[{"role":"user","content":[{"type":"text","text":"<system-reminder>skills list</system-reminder>\nfix it"}]}],
			"tools":[{"name":"Bash","input_schema":{"type":"object"}},{"name":"mcp__gh__issue","input_schema":{}},{"type":"web_search_20250305","name":"web_search"}]}`,
			FormatAnthropic, []string{"system|You are Claude.", "system|Tone", "reminders|", "user|", "tools|Bash", "mcp|mcp__gh__issue", "tools|web_search"}},
		{"openai responses", "/v1/responses", `{"model":"m","instructions":"base prompt",
			"input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"# Dev\nrules"}]},
				{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]},
				{"type":"function_call","name":"x"}],
			"tools":[{"type":"function","name":"shell","parameters":{}},{"type":"web_search"}]}`,
			FormatResponses, []string{"system|base prompt", "system|Dev", "user|", "tools|shell", "tools|web_search"}},
		{"responses with a string input", "/responses", `{"input":"hello"}`, FormatResponses, []string{"user|"}},
		{"chat by shape", "/whatever", `{"messages":[{"role":"user","content":"x"}]}`, FormatChat, []string{"user|"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format, items, err := Parse(tc.path, []byte(tc.body), Options{MCPServers: []string{"github"}})
			if err != nil || format != tc.format {
				t.Fatalf("format %q err %v", format, err)
			}
			got := kindsLabels(items)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
	for _, body := range []string{`not json`, `{"model":"m"}`, `[1,2]`} {
		if _, _, err := Parse("/x", []byte(body), Options{}); err != ErrUnknownFormat {
			t.Fatalf("%s: err %v, want ErrUnknownFormat", body, err)
		}
	}
}

func TestToolItemKeepsSchema(t *testing.T) {
	_, items, _ := Parse("/chat/completions", []byte(`{"messages":[],"tools":[ {"type": "function", "function": {"name": "read"}} ]}`), Options{})
	if len(items) != 1 || items[0].Text != `{"type":"function","function":{"name":"read"}}` {
		t.Fatalf("the tool text is its compact schema: %+v", items)
	}
}

func TestIsMCP(t *testing.T) {
	for _, tc := range []struct {
		name    string
		servers []string
		want    bool
	}{
		{"mcp__gh__x", nil, true},
		{"read", []string{"gh"}, false},
		{"gh_issue", []string{"gh"}, true},
		{"my_server_x", []string{"my.server"}, true},
		{"grep", []string{""}, false},
	} {
		if got := isMCP(tc.name, tc.servers); got != tc.want {
			t.Errorf("isMCP(%q, %q) = %v", tc.name, tc.servers, got)
		}
	}
}
