package capture

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// Wire formats of a captured request. Parsers go by format, not by tool:
// opencode speaks whichever its provider's SDK does.
const (
	FormatChat      = "openai-chat"        // OpenAI Chat Completions
	FormatResponses = "openai-responses"   // OpenAI Responses
	FormatAnthropic = "anthropic-messages" // Anthropic Messages
)

// ErrUnknownFormat means the body is none of the known wire formats.
var ErrUnknownFormat = errors.New("unknown request format")

// Options tune the split of one request.
type Options struct {
	// MCPServers are the tool's MCP server names: opencode names their tools
	// "<server>_<tool>" (the server sanitized), which nothing else tells
	// apart from a built-in tool. "mcp__<server>__" names are MCP anyway.
	MCPServers []string
}

// Detect tells the wire format of a request by its path and top-level keys;
// "" when it is none of them.
func Detect(path string, body []byte) string {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil {
		return ""
	}
	switch {
	case strings.HasSuffix(path, "/chat/completions"):
		return FormatChat
	case strings.HasSuffix(path, "/messages") || top["system"] != nil || top["anthropic_version"] != nil:
		return FormatAnthropic
	case strings.HasSuffix(path, "/responses") || top["input"] != nil || top["instructions"] != nil:
		return FormatResponses
	case top["messages"] != nil:
		return FormatChat
	}
	return ""
}

// Parse splits a captured request into context items: the prefix parts
// (kinds system, skills, instructions, reminders, tools, mcp) and the first
// user message (kind user). Tokens are estimated from each item's text.
func Parse(path string, body []byte, opt Options) (format string, items []provider.ContextItem, err error) {
	switch format = Detect(path, body); format {
	case FormatChat:
		items, err = ParseChat(body, opt)
	case FormatResponses:
		items, err = ParseResponses(body, opt)
	case FormatAnthropic:
		items, err = ParseAnthropic(body, opt)
	default:
		err = ErrUnknownFormat
	}
	return format, items, err
}

// ParseChat splits an OpenAI Chat Completions request: system and developer
// messages by SplitSystem, the user messages before the first answer, and
// one item per tool.
func ParseChat(body []byte, opt Options) ([]provider.ContextItem, error) {
	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	var items []provider.ContextItem
	for _, m := range req.Messages {
		if m.Role == "assistant" || m.Role == "tool" {
			break // the prefix ends where the conversation starts
		}
		text := contentText(m.Content)
		switch m.Role {
		case "system", "developer":
			items = append(items, SplitSystem(text)...)
		case "user":
			items = append(items, userItems(text)...)
		}
	}
	for _, raw := range req.Tools {
		var t struct {
			Type     string `json:"type"`
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		}
		json.Unmarshal(raw, &t)
		name := t.Function.Name
		if name == "" {
			name = t.Type
		}
		items = append(items, toolItem(name, raw, opt))
	}
	return items, nil
}

// ParseResponses splits an OpenAI Responses request: instructions and
// system/developer input messages by SplitSystem, user input messages, and
// one item per tool.
func ParseResponses(body []byte, opt Options) ([]provider.ContextItem, error) {
	var req struct {
		Instructions string            `json:"instructions"`
		Input        json.RawMessage   `json:"input"`
		Tools        []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	items := SplitSystem(req.Instructions)
	var s string
	if json.Unmarshal(req.Input, &s) == nil {
		items = append(items, userItems(s)...)
	} else {
		var in []struct {
			Type    string          `json:"type"`
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		json.Unmarshal(req.Input, &in)
		for _, m := range in {
			if (m.Type != "" && m.Type != "message") || m.Role == "assistant" {
				break
			}
			text := contentText(m.Content)
			if m.Role == "user" {
				items = append(items, userItems(text)...)
			} else {
				items = append(items, SplitSystem(text)...)
			}
		}
	}
	for _, raw := range req.Tools {
		var t struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}
		json.Unmarshal(raw, &t)
		name := t.Name
		if name == "" {
			name = t.Type
		}
		items = append(items, toolItem(name, raw, opt))
	}
	return items, nil
}

// ParseAnthropic splits an Anthropic Messages request: the system blocks by
// SplitSystem, the first user message (its <system-reminder> blocks apart),
// and one item per tool.
func ParseAnthropic(body []byte, opt Options) ([]provider.ContextItem, error) {
	var req struct {
		System   json.RawMessage `json:"system"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	items := SplitSystem(contentText(req.System))
	if len(req.Messages) > 0 && req.Messages[0].Role == "user" {
		items = append(items, userItems(contentText(req.Messages[0].Content))...)
	}
	for _, raw := range req.Tools {
		var t struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}
		json.Unmarshal(raw, &t)
		name := t.Name
		if name == "" {
			name = t.Type
		}
		items = append(items, toolItem(name, raw, opt))
	}
	return items, nil
}

// contentText is a message content as text: a string, or the text of its
// parts (text, input_text) joined by blank lines.
func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	json.Unmarshal(raw, &parts)
	var texts []string
	for _, p := range parts {
		if p.Text != "" {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "\n\n")
}

var reminderRe = regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>`)

// userItems splits user text into the injected <system-reminder> blocks
// (kind reminders) and what the human typed (kind user).
func userItems(text string) []provider.ContextItem {
	var items []provider.ContextItem
	rest := reminderRe.ReplaceAllStringFunc(text, func(r string) string {
		items = append(items, provider.TextItem("reminders", "", r))
		return ""
	})
	if strings.TrimSpace(rest) != "" {
		items = append(items, provider.TextItem("user", "", strings.TrimSpace(rest)))
	}
	return items
}

// toolItem is one tool schema; its text is the schema as sent (compacted).
func toolItem(name string, raw json.RawMessage, opt Options) provider.ContextItem {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		b.Reset()
		b.Write(raw)
	}
	kind := "tools"
	if isMCP(name, opt.MCPServers) {
		kind = "mcp"
	}
	return provider.TextItem(kind, name, b.String())
}

var unsafeName = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

func isMCP(name string, servers []string) bool {
	if strings.HasPrefix(name, "mcp__") {
		return true
	}
	for _, s := range servers {
		if p := unsafeName.ReplaceAllString(s, "_") + "_"; p != "_" && strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// chunk is a span of system prompt lines on its way to an item.
type chunk struct {
	kind, label string
	lines       []string
}

// SplitSystem cuts a system prompt into items. Known blocks get their own
// kind: <available_skills> (with the paragraph that introduces it) is
// "skills", each "Instructions from: <path>" file is "instructions" labelled
// with the path, <env> (with its intro) and "Today's date" are "reminders".
// The rest is "system", cut at top-level markdown headings and labelled with
// the heading, or with its first line when it has none. The heading cut is
// a heuristic; text in an unknown shape just stays one system item.
func SplitSystem(text string) []provider.ContextItem {
	var out []provider.ContextItem
	var cur *chunk
	flush := func() {
		if cur == nil {
			return
		}
		body := strings.Trim(strings.Join(cur.lines, "\n"), "\n")
		if strings.TrimSpace(body) != "" {
			label := cur.label
			if cur.kind == "system" && label == "" {
				label = firstLine(body)
			}
			out = append(out, provider.TextItem(cur.kind, label, body))
		}
		cur = nil
	}
	start := func(kind, label string, lines ...string) {
		flush()
		cur = &chunk{kind: kind, label: label, lines: lines}
	}
	// intro moves the paragraph right before a block into it when the
	// paragraph mentions the block ("Skills provide…", "…the environment…")
	intro := func(word string) []string {
		if cur == nil {
			return nil
		}
		j := len(cur.lines)
		for j > 0 {
			l := strings.TrimSpace(cur.lines[j-1])
			if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "Instructions from: ") {
				break
			}
			j--
		}
		para := cur.lines[j:]
		if len(para) == 0 || !strings.Contains(strings.ToLower(strings.Join(para, "\n")), word) {
			return nil
		}
		cur.lines = cur.lines[:j]
		return append([]string(nil), para...)
	}

	mode, fence := "", false // mode: "" text, "skills"/"env" inside a block, "instr" inside a file
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if mode == "skills" || mode == "env" {
			cur.lines = append(cur.lines, line)
			if t == "</available_skills>" || t == "</env>" {
				flush()
				mode = ""
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "Instructions from: "):
			start("instructions", strings.TrimSpace(strings.TrimPrefix(line, "Instructions from: ")), line)
			mode, fence = "instr", false
		case t == "<available_skills>":
			p := intro("skill")
			start("skills", "", append(p, line)...)
			mode = "skills"
		case t == "<env>":
			p := intro("environment")
			start("reminders", "env", append(p, line)...)
			mode = "env"
		case strings.HasPrefix(line, "Today's date"):
			start("reminders", "date", line)
			flush()
			mode = ""
		case mode == "instr":
			// an instruction file has headings of its own: it runs until
			// the next known block
			cur.lines = append(cur.lines, line)
		default:
			if strings.HasPrefix(t, "```") {
				fence = !fence
			}
			if !fence && strings.HasPrefix(line, "# ") {
				start("system", strings.TrimSpace(strings.TrimPrefix(line, "# ")), line)
				continue
			}
			if cur == nil {
				cur = &chunk{kind: "system"}
			}
			cur.lines = append(cur.lines, line)
		}
	}
	flush()
	return out
}

// firstLine labels a system section without a heading.
func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	l = strings.TrimSpace(l)
	if utf8.RuneCountInString(l) > 60 {
		l = string([]rune(l)[:60]) + "…"
	}
	return l
}
