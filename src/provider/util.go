package provider

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// ActiveWindowMS is how recently a session must have been updated to count as "active".
const ActiveWindowMS = 15 * 60 * 1000

// BeatWindowMS is the longest "recent" window the UI offers: by default
// sessions updated within it carry beats so the ECG can span that window.
const BeatWindowMS = 24 * 60 * 60 * 1000

// DefaultBeatsFrom is the beat window start BuildTree uses: BeatWindowMS back from nowMS.
func DefaultBeatsFrom(nowMS int64) int64 { return nowMS - BeatWindowMS }

// WantBeats reports whether n carries beats when the ECG may show calls from
// beatsFrom on: it is active or was updated after beatsFrom.
func WantBeats(n *SessionNode, beatsFrom int64) bool {
	return n.Active || n.Updated > beatsFrom
}

// ClipBeats drops, in place and through the whole tree, the beats that ended
// before from; an in-flight beat (end 0) is always kept.
func ClipBeats(nodes []*SessionNode, from int64) {
	for _, n := range nodes {
		if n.Beats != nil {
			kept := n.Beats[:0]
			for _, b := range n.Beats {
				if b[1] == 0 || b[1] >= from || b[0] >= from {
					kept = append(kept, b)
				}
			}
			n.Beats = kept
		}
		ClipBeats(n.Children, from)
	}
}

// WaitBeforeMS is the time the session waited on a human before calls[i]: the
// gap since the previous call when calls[i] was triggered by human input, else 0.
func WaitBeforeMS(calls []CallRec, i int) int64 {
	if i <= 0 || i >= len(calls) || calls[i].Hu == TrigNone {
		return 0
	}
	if w := calls[i].Time - calls[i-1].Time; w > 0 {
		return w
	}
	return 0
}

// ActiveDur is dur minus all human waiting periods found in calls, never below 0.
func ActiveDur(dur int64, calls []CallRec) int64 {
	for i := range calls {
		dur -= WaitBeforeMS(calls, i)
	}
	if dur < 0 {
		return 0
	}
	return dur
}

// askNoise matches spans whose question marks are not questions: fenced and
// inline code, and URLs.
var askNoise = regexp.MustCompile("(?s)```.*?```|`[^`\n]*`|https?://\\S+")

// askMark matches a question mark that ends a sentence.
var askMark = regexp.MustCompile(`[?？]+(?:$|[\s*_)"'»:])`)

// AsksInText reports whether an assistant text puts a question to the human:
// a sentence-ending question mark anywhere outside code and URLs.
func AsksInText(texts []string) bool {
	return askMark.MatchString(askNoise.ReplaceAllString(strings.Join(texts, "\n"), " "))
}

// IsAskTool reports whether a tool name is a question-to-the-human tool
// (opencode question, Claude AskUserQuestion, Copilot ask_user).
func IsAskTool(name string) bool {
	return name == "question" || name == "AskUserQuestion" || name == "ask_user"
}

// SegInputMax is the character cap on a Seg's tool input and output.
const SegInputMax = 4000

// ToolInput renders a tool's input for a Seg: the shell command when the
// input carries one, else the input as JSON, cut at SegInputMax characters.
func ToolInput(v any) string {
	if m, ok := v.(map[string]any); ok {
		if c, ok := m["command"].(string); ok && c != "" {
			v = c
		}
	}
	return segClip(v)
}

// InputText renders a tool's input as plain text: the shell command when the
// input carries one, else one "key: value" line per field, sorted by key, with
// non-string values as compact JSON. Other values are returned as they are.
func InputText(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if c, ok := m["command"].(string); ok && c != "" {
		return c
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		s, ok := m[k].(string)
		if !ok {
			b, _ := json.Marshal(m[k])
			s = string(b)
		}
		lines = append(lines, k+": "+s)
	}
	return strings.Join(lines, "\n")
}

// ToolOutput renders a tool's reply for a Seg, cut at SegInputMax characters.
func ToolOutput(v any) string {
	return segClip(v)
}

func segClip(v any) string {
	s, _ := Clip(v)
	if r := []rune(s); len(r) > SegInputMax {
		s = string(r[:SegInputMax]) + "…"
	}
	return s
}

// TriggerMax is the per-value character cap on trigger part text.
const TriggerMax = 60000

// Clip truncates a trigger part value at TriggerMax characters; non-string
// values are rendered as indented JSON (unicode kept raw).
func Clip(v any) (string, bool) {
	if v == nil {
		return "", false
	}
	s, ok := v.(string)
	if !ok {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", " ")
		if err := enc.Encode(v); err != nil {
			return "", false
		}
		s = strings.TrimRight(buf.String(), "\n")
	}
	r := []rune(s)
	if len(r) > TriggerMax {
		return string(r[:TriggerMax]), true
	}
	return s, false
}

// ExpandUser expands a leading "~" to the user's home directory.
func ExpandUser(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
		}
	}
	return p
}

// ByModelAdd accumulates the sums s into m under model, copying s.
func ByModelAdd(m map[string]*SubtreeSums, model string, s *SubtreeSums) {
	if model == "" || s == nil {
		return
	}
	if cur, ok := m[model]; ok {
		cur.In += s.In
		cur.Out += s.Out
		cur.Reason += s.Reason
		cur.Cr += s.Cr
		cur.Cw += s.Cw
		return
	}
	c := *s
	m[model] = &c
}

// ByModelMerge merges every entry of src into dst.
func ByModelMerge(dst, src map[string]*SubtreeSums) {
	for k, v := range src {
		ByModelAdd(dst, k, v)
	}
}

// Root is a provider's data directory, switchable at runtime. Def is the
// autodetected path used when nothing was picked.
type Root struct {
	mu   sync.RWMutex
	path string
	def  string
}

// NewRoot starts at the autodetected path def.
func NewRoot(def string) *Root { return &Root{path: def, def: def} }

// Get returns the current path.
func (r *Root) Get() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.path
}

// Default returns the autodetected path.
func (r *Root) Default() string { return r.def }

// Switch validates path with check and makes it current; an empty path means
// the default. On error the previous path stays and the error names the path.
func (r *Root) Switch(path string, check func(string) error) error {
	path = ExpandUser(strings.TrimSpace(path))
	if path == "" {
		path = r.def
	}
	path = filepath.Clean(path)
	if err := check(path); err != nil {
		return err
	}
	r.mu.Lock()
	r.path = path
	r.mu.Unlock()
	return nil
}
