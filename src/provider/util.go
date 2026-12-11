package provider

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// TailFile applies apply to every complete '\n'-terminated line of path from
// byte offset on, returning the offset past the last complete line; an
// unterminated trailing line is left for a later call. Open or seek errors
// leave the offset unchanged.
func TailFile(path string, offset int64, apply func([]byte)) int64 {
	fh, err := os.Open(path)
	if err != nil {
		return offset
	}
	defer fh.Close()
	if _, err := fh.Seek(offset, io.SeekStart); err != nil {
		return offset
	}
	r := bufio.NewReaderSize(fh, 256*1024)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return offset
		}
		offset += int64(len(line))
		apply(line)
	}
}

// FileRewritten reports whether cur shows the file was replaced, truncated or
// rewritten in place since prev; a nil prev counts as rewritten.
func FileRewritten(prev, cur os.FileInfo) bool {
	return prev == nil || !os.SameFile(prev, cur) || cur.Size() < prev.Size() ||
		(cur.Size() == prev.Size() && !cur.ModTime().Equal(prev.ModTime()))
}

// markLen is how many bytes before the parsed offset ReadMark keeps.
const markLen = 64

// ReadMark returns the up to markLen bytes of path that end at offset (nil
// when they cannot be read), the mark FileReplaced checks on the next read.
func ReadMark(path string, offset int64) []byte {
	if offset <= 0 {
		return nil
	}
	start := max(offset-markLen, 0)
	fh, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer fh.Close()
	b := make([]byte, offset-start)
	if _, err := fh.ReadAt(b, start); err != nil {
		return nil
	}
	return b
}

// FileReplaced is FileRewritten plus a content check for a file that grew on
// the same inode: the bytes before the parsed offset must still be the mark
// ReadMark took after the last parse, else the file was rewritten in place
// (truncated and written longer) rather than appended to.
func FileReplaced(path string, prev, cur os.FileInfo, offset int64, mark []byte) bool {
	if FileRewritten(prev, cur) {
		return true
	}
	if FileUnchanged(prev, cur) {
		return false
	}
	return !bytes.Equal(ReadMark(path, offset), mark)
}

// FileUnchanged reports whether cur matches prev in size and mtime.
func FileUnchanged(prev, cur os.FileInfo) bool {
	return prev != nil && cur.Size() == prev.Size() && cur.ModTime().Equal(prev.ModTime())
}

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

// ClipBeats drops, through the whole tree, the beats that ended before from;
// an in-flight beat (end 0) is always kept. Each node gets a new Beats slice,
// the old backing array is left as it was.
func ClipBeats(nodes []*SessionNode, from int64) {
	for _, n := range nodes {
		if n.Beats != nil {
			// a new slice: the old backing array may be shared with a cache
			kept := make([]Beat, 0, len(n.Beats))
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

// StartCtx is SessionNode.StartCtx for a session's own calls as SessionCalls
// returns them: the ctx of the first one, 0 when there is none.
func StartCtx(calls []CallRec) int64 {
	if len(calls) == 0 {
		return 0
	}
	return calls[0].Ctx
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
	if c, cut := clipRunes(s, SegInputMax); cut {
		return c + "…"
	}
	return s
}

// TextPart clips text into a text trigger part.
func TextPart(text string) TriggerPartText {
	t, cut := Clip(text)
	return TriggerPartText{Kind: "text", Text: t, Cut: cut}
}

// ToolPart clips a tool's input and output into a tool trigger part.
func ToolPart(name, status, input, output any) TriggerPartTool {
	in, ci := Clip(input)
	out, co := Clip(output)
	return TriggerPartTool{Kind: "tool", Tool: name, Status: status, Input: in, CutI: ci, Output: out, CutO: co}
}

// clipRunes cuts s to its first max runes without converting it to []rune.
// The cut copy does not pin the long original in memory.
func clipRunes(s string, max int) (string, bool) {
	if len(s) <= max { // no more bytes than max: no more runes either
		return s, false
	}
	n := 0
	for i := range s {
		if n == max {
			return strings.Clone(s[:i]), true
		}
		n++
	}
	return s, false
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
	return clipRunes(s, TriggerMax)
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

// FlagValue returns the value of flag name given as "--x V", "-x V", "--x=V"
// or "-x=V", and whether it was present; an empty value still reports present.
func FlagValue(argv []string, name string) (string, bool) {
	short := "-" + strings.TrimPrefix(name, "--")
	for i, a := range argv {
		if a == name || a == short {
			if i+1 < len(argv) {
				return argv[i+1], true
			}
			continue
		}
		if v, ok := strings.CutPrefix(a, name+"="); ok {
			return v, true
		}
		if v, ok := strings.CutPrefix(a, short+"="); ok {
			return v, true
		}
	}
	return "", false
}

// RODSN builds a read-only sqlite file: URI for path, percent-encoding every
// byte outside alnum, "-._~/:".
func RODSN(path string) string {
	var b strings.Builder
	for _, r := range path {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			strings.ContainsRune("-._~/:", r) {
			b.WriteRune(r)
			continue
		}
		for _, c := range []byte(string(r)) {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return "file:" + b.String() + "?mode=ro"
}

// OptString returns v as an any, nil when v is empty so JSON gets null.
func OptString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// DirAt reports whether path is an existing directory; the error names the path.
func DirAt(path string) error {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return nil
	}
	return fmt.Errorf("directory not found: %s", path)
}

// ParseMS parses an RFC3339Nano timestamp into unix ms, 0 when invalid.
func ParseMS(ts string) int64 {
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return t.UnixMilli()
	}
	return 0
}

// TouchMS widens the [first,last] time span with ms: first keeps the earliest
// non-zero time, last the latest; a non-positive ms changes nothing.
func TouchMS(ms int64, first, last *int64) {
	if ms <= 0 {
		return
	}
	if *first == 0 || ms < *first {
		*first = ms
	}
	*last = max(*last, ms)
}

// ByModelAdd accumulates the sums s into m under model, copying s.
func ByModelAdd(m map[string]*SubtreeSums, model string, s *SubtreeSums) {
	if model == "" || s == nil {
		return
	}
	if cur, ok := m[model]; ok {
		cur.Add(*s)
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

// FillSubtree sums the token totals of n and its descendants into n.Subtree,
// merges the children's ByModel maps into n's and sorts every child list with
// sortChildren (nil keeps the order). It returns n's subtree sums.
func FillSubtree(n *SessionNode, sortChildren func([]*SessionNode)) SubtreeSums {
	t := SubtreeSums{In: n.In, Out: n.Out, Reason: n.Reason, Cr: n.Cr, Cw: n.Cw}
	for _, c := range n.Children {
		t.Add(FillSubtree(c, sortChildren))
		if len(c.ByModel) > 0 {
			if n.ByModel == nil {
				n.ByModel = map[string]*SubtreeSums{}
			}
			ByModelMerge(n.ByModel, c.ByModel)
		}
	}
	n.Subtree = &t
	if sortChildren != nil {
		sortChildren(n.Children)
	}
	return t
}

// SortNodes orders nodes newest first. A resumed session copies its history
// and so shares its start time with the one it continues: the id settles such
// ties, else the two would swap places from scan to scan.
func SortNodes(ns []*SessionNode) {
	sort.Slice(ns, func(i, j int) bool {
		if ns[i].Created != ns[j].Created {
			return ns[i].Created > ns[j].Created
		}
		return ns[i].ID < ns[j].ID
	})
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
