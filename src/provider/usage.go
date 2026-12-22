package provider

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"runtime"
	"strings"
)

// Usage kinds: what a session called besides plain tools.
const (
	UsageSkill = "skill" // a skill was loaded (Via: tool | slash | read | shell)
	UsageAgent = "agent" // a subagent was launched (Name: its type)
	UsageHook  = "hook"  // a hook ran (Via: its event)
)

// Usage is one entry of /api/usage. Only what the session's records say,
// no guesses: a skill tool call, a slash command that expanded a skill, a
// read of a SKILL.md file; a subagent launch; a hook the harness recorded.
// Session, Agent and Depth are filled by the dashboard (the session the
// entry belongs to in the walked subtree).
type Usage struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Time   int64  `json:"time"`
	Via    string `json:"via,omitempty"`
	Detail string `json:"detail,omitempty"`
	Mid    string `json:"mid,omitempty"`
	Sub    string `json:"sub,omitempty"`
	Err    bool   `json:"err,omitempty"`
	File   string `json:"file,omitempty"`
	Lines  string `json:"lines,omitempty"`
	Local  string `json:"-"`

	Session string `json:"session,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Depth   int    `json:"depth"`
}

// UsageProvider is implemented by providers that record usage the segments
// do not carry (hooks, skills expanded from a slash command). SessionUsage
// returns only those extras; SegUsage covers the rest for every provider.
type UsageProvider interface {
	SessionUsage(sid string) ([]Usage, error)
}

var (
	// skillArgRe takes the skill name from a skill tool's input JSON
	skillArgRe = regexp.MustCompile(`"(?:skill|name|command)"\s*:\s*"([^"]+)"`)
	// skillFileRe takes the skill's directory name from a SKILL.md path
	// (also inside JSON, where backslashes are doubled)
	skillFileRe = regexp.MustCompile(`([^/\\"'\s]+)[/\\]+SKILL\.md`)
)

// readTools are the file-read tools of the providers (Claude Code, opencode,
// Codex), lower case.
var readTools = map[string]bool{"read": true, "view": true, "read_file": true, "readfile": true}

// SegUsage lists the skills and subagents a session's segments show: a
// subagent span, a skill tool call, a file-read tool or a shell command
// that reads a SKILL.md.
func SegUsage(segs []Seg) []Usage {
	var out []Usage
	for _, g := range segs {
		switch g.Kind {
		case SegSub:
			out = append(out, Usage{Kind: UsageAgent, Name: g.Name, Time: g.Start, Mid: g.Mid, Sub: g.Sub, Err: g.Err})
		case SegTool:
			if u, ok := segSkill(g); ok {
				out = append(out, u)
			}
		}
	}
	return out
}

func segSkill(g Seg) (Usage, bool) {
	u := Usage{Kind: UsageSkill, Time: g.Start, Mid: g.Mid, Err: g.Err}
	name := strings.ToLower(g.Name)
	if name == "skill" {
		u.Via = "tool"
		if m := skillArgRe.FindStringSubmatch(g.Input); m != nil {
			u.Name = m[1]
		} else if m := skillFileRe.FindStringSubmatch(g.Input); m != nil {
			u.Name = m[1]
		}
		u.Name = strings.TrimPrefix(u.Name, "/")
		if u.Name == "" {
			u.Name = "?"
		}
		return u, true
	}
	for _, op := range SegFileOps([]Seg{g}) {
		p := strings.ReplaceAll(op.Path, `\`, "/")
		if (op.Via == "read" || op.Via == "shell") && strings.EqualFold(path.Base(p), "SKILL.md") {
			u.Name, u.Via, u.Detail = path.Base(path.Dir(p)), op.Via, g.Name+": "+g.Input
			return u, true
		}
	}
	return u, false
}

// UsageSkillDir is an internal entry a UsageProvider returns when a skill
// was loaded and the tool recorded its directory: Name the skill, Detail the
// directory as recorded, Local where this process can read it. The dashboard
// matches file reads against these directories and does not list them.
const UsageSkillDir = "skilldir"

// UsageSkillFile is a file inside a loaded skill's directory that was read
// (Via "read") or searched (Via "search"); File is its path relative to the
// skill directory, Lines the range read when the read had one.
const UsageSkillFile = "skillfile"

// FileOp Via: "read" a read tool (its errors are recorded), "search" a search
// tool, "shell" a read command in a shell (cat, head, sed …): the command
// was run on that path, whether it printed the file the record cannot tell.
// FileOp is one file read or search a session's tool calls name by an
// absolute path, in the tool input literally (no shell expansion, no cwd).
type FileOp struct {
	Path  string
	Via   string // read | search
	Time  int64
	Mid   string
	Lines string // "10-60" for a read with offset/limit
	Tool  string
	Err   bool
}

var (
	// searchTools: content and name search tools of the providers, lower case
	searchTools = map[string]bool{"grep": true, "glob": true}
	// shellReadCmds print files given as arguments
	shellReadCmds = map[string]bool{"cat": true, "head": true, "tail": true, "sed": true, "less": true, "more": true,
		"bat": true, "get-content": true, "gc": true, "nl": true}
	globCharRe = regexp.MustCompile(`[*?\[{]`)
)

// SegFileOps lists the file reads and searches in a session's segments that
// name an absolute path: a read tool's path, a search tool's path (or the
// literal part of an absolute glob), a read command's absolute arguments.
// Relative paths are skipped: they depend on a working directory the
// records do not pin down.
func SegFileOps(segs []Seg) []FileOp {
	var out []FileOp
	for _, g := range segs {
		if g.Kind != SegTool {
			continue
		}
		name := strings.ToLower(g.Name)
		op := FileOp{Time: g.Start, Mid: g.Mid, Tool: g.Name, Err: g.Err}
		in := map[string]any{}
		isJSON := json.Unmarshal([]byte(g.Input), &in) == nil
		switch {
		case readTools[name] && isJSON:
			p := firstString(in, "file_path", "filePath", "path")
			if !IsAbsPath(p) {
				continue
			}
			op.Path, op.Via = p, "read"
			off, lim := num(in["offset"]), num(in["limit"])
			if off > 0 || lim > 0 {
				from := max(off, 1)
				if lim > 0 {
					op.Lines = fmt.Sprintf("%d-%d", from, from+lim-1)
				} else {
					op.Lines = fmt.Sprintf("%d-", from)
				}
			}
			out = append(out, op)
		case searchTools[name] && isJSON:
			p := firstString(in, "path")
			if p == "" {
				if pat := firstString(in, "pattern"); IsAbsPath(pat) && name == "glob" {
					p = pat[:globCharRe.FindStringIndex(pat + "*")[0]]
				}
			}
			if !IsAbsPath(p) {
				continue
			}
			op.Path, op.Via, op.Lines = p, "search", ""
			out = append(out, op)
		case !isJSON && !strings.HasSuffix(g.Input, "…"):
			for _, a := range shellReads(g.Input, 0) {
				o := op
				o.Path, o.Via = a, "shell"
				out = append(out, o)
			}
		}
	}
	return out
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func num(v any) int {
	if f, ok := v.(float64); ok && f > 0 {
		return int(f)
	}
	return 0
}

// shellFields splits a command into words, honouring single and double
// quotes; words with a shell expansion ($, `, ~) are dropped, so only
// literal paths are left.
func shellFields(s string) []string {
	var out []string
	var b strings.Builder
	var q rune
	has, dyn := false, false
	flush := func() {
		if has && !dyn {
			out = append(out, b.String())
		}
		b.Reset()
		has, dyn = false, false
	}
	for _, r := range s {
		switch {
		case q != 0:
			if r == q {
				q = 0
			} else {
				if q == '"' && (r == '$' || r == '`') {
					dyn = true
				}
				b.WriteRune(r)
			}
		case r == '\'' || r == '"':
			q, has = r, true
		case r == ' ' || r == '\t' || r == '\r':
			flush()
		default:
			if r == '$' || r == '`' || (r == '~' && !has) {
				dyn = true
			}
			b.WriteRune(r)
			has = true
		}
	}
	flush()
	return out
}

// IsAbsPath: a POSIX absolute path, a Windows drive path or a UNC path.
func IsAbsPath(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\\`) {
		return len(p) > 1
	}
	return len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') &&
		(p[0]|0x20 >= 'a' && p[0]|0x20 <= 'z')
}

var wslUNCRe = regexp.MustCompile(`(?i)^//wsl(?:\.localhost|\$)/[^/]+(/.*)?$`)
var mntRe = regexp.MustCompile(`^/mnt/([a-zA-Z])(/.*)?$`)

// NormPath brings the spellings of one file to one form, so paths recorded
// on Windows, in WSL and through \\wsl.localhost compare equal: forward
// slashes, no WSL UNC prefix, /mnt/<d>/ as <d>:/, drive paths lower case
// (Windows paths ignore case), no repeated or trailing slashes, no "." or
// ".." parts.
func NormPath(p string) string { return normPath(p, true) }

// NormPathCase is NormPath keeping the case of drive paths, for display.
func NormPathCase(p string) string { return normPath(p, false) }

func normPath(p string, lower bool) string {
	p = strings.ReplaceAll(p, `\`, "/")
	if m := wslUNCRe.FindStringSubmatch(p); m != nil {
		p = m[1]
		if p == "" {
			p = "/"
		}
	}
	if m := mntRe.FindStringSubmatch(p); m != nil {
		p = m[1] + ":" + m[2]
	}
	unc := strings.HasPrefix(p, "//")
	p = path.Clean(p)
	if unc {
		p = "/" + p
	}
	if len(p) >= 2 && p[1] == ':' {
		if lower {
			p = strings.ToLower(p)
		} else {
			p = strings.ToLower(p[:1]) + p[1:]
		}
		if len(p) == 2 {
			p += "/"
		}
	}
	return p
}

// LocalPath maps a path recorded by a tool to one this process can open,
// given where the tool's data was read from (dataRoot): a POSIX path of a
// WSL tool read from Windows gets the data root's \\wsl.localhost\<distro>
// prefix, /mnt/<d>/ becomes <d>:/ on Windows; a Windows drive path read from
// WSL becomes /mnt/<d>/.
func LocalPath(recorded, dataRoot string) string {
	r := strings.ReplaceAll(recorded, `\`, "/")
	if runtime.GOOS == "windows" {
		if m := mntRe.FindStringSubmatch(r); m != nil {
			return m[1] + ":" + m[2]
		}
		if strings.HasPrefix(r, "/") && !strings.HasPrefix(r, "//") {
			root := strings.ReplaceAll(dataRoot, `\`, "/")
			if m := regexp.MustCompile(`(?i)^//wsl(?:\.localhost|\$)/[^/]+`).FindString(root); m != "" {
				return m + r
			}
		}
		return recorded
	}
	if len(r) > 2 && r[1] == ':' && r[2] == '/' {
		return "/mnt/" + strings.ToLower(r[:1]) + r[2:]
	}
	return recorded
}

// UsageData is what UsageBatch tells about one session: its segments and
// the extras SessionUsage would return.
type UsageData struct {
	Segs  []Seg
	Extra []Usage
}

// UsageBatcher is implemented by providers that can read the segments and
// usage of many sessions in one pass over their data (one scan instead of
// one per session); sessions it cannot find are left out of the map.
type UsageBatcher interface {
	UsageBatch(sids []string) map[string]UsageData
}

var heredocRe = regexp.MustCompile(`<<-?\s*(?:'([^']+)'|"([^"]+)"|\\?([A-Za-z_][A-Za-z0-9_]*))`)

// stripHeredocs drops the bodies of here-documents: text fed to a command,
// not paths it opens (cat > f <<EOF … writes f).
func stripHeredocs(s string) string {
	lines := strings.Split(s, "\n")
	var out []string
	var ends []string
	for _, l := range lines {
		if len(ends) > 0 {
			if strings.TrimLeft(l, "\t") == ends[0] {
				ends = ends[1:]
			}
			continue
		}
		out = append(out, l)
		for _, m := range heredocRe.FindAllStringSubmatch(l, -1) {
			ends = append(ends, m[1]+m[2]+m[3])
		}
	}
	return strings.Join(out, "\n")
}

var redirRe = regexp.MustCompile(`^(?:\d*|&)(?:>>?|<|>&|<&)`)

// shellReadArgs returns the arguments a read command opens: not options,
// not redirection targets (cat > f writes f); none for sed -i (it edits).
func shellReadArgs(f []string) []string {
	if strings.EqualFold(f[0], "sed") {
		for _, a := range f[1:] {
			if a == "-i" || strings.HasPrefix(a, "-i") || a == "--in-place" || strings.HasPrefix(a, "--in-place=") {
				return nil
			}
		}
	}
	var out []string
	for i := 1; i < len(f); i++ {
		a := f[i]
		if m := redirRe.FindString(a); m != "" {
			if a == m {
				i++ // the target is the next word
			}
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		out = append(out, a)
	}
	return out
}

// shellReads returns the absolute paths the read commands of a shell script
// are given: here-document bodies dropped, commands split at unquoted ; | &
// and newlines, bash/sh/zsh -c scripts and wsl wrappers looked into.
func shellReads(script string, depth int) []string {
	if depth > 3 {
		return nil
	}
	var out []string
	for _, f := range shellCommands(stripHeredocs(script)) {
		f = unwrapCommand(f)
		if len(f) == 0 {
			continue
		}
		cmd := strings.ToLower(path.Base(strings.ReplaceAll(f[0], `\`, "/")))
		cmd = strings.TrimSuffix(cmd, ".exe")
		if cmd == "bash" || cmd == "sh" || cmd == "zsh" {
			for i := 1; i+1 < len(f); i++ {
				if strings.HasPrefix(f[i], "-") && !strings.HasPrefix(f[i], "--") && strings.HasSuffix(f[i], "c") {
					out = append(out, shellReads(f[i+1], depth+1)...)
					break
				}
			}
			continue
		}
		if len(f) < 2 || !shellReadCmds[cmd] {
			continue
		}
		f[0] = cmd
		for _, a := range shellReadArgs(f) {
			if IsAbsPath(a) {
				out = append(out, a)
			}
		}
	}
	return out
}

// unwrapCommand drops leading VAR=value words and a wsl wrapper (wsl [-d
// distro] [-u user] [--cd dir] [-e|--exec|--] cmd …), leaving the command.
func unwrapCommand(f []string) []string {
	for len(f) > 0 && regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`).MatchString(f[0]) {
		f = f[1:]
	}
	if len(f) == 0 {
		return f
	}
	if w := strings.ToLower(f[0]); w == "wsl" || w == "wsl.exe" {
		f = f[1:]
		for len(f) > 0 {
			switch f[0] {
			case "-d", "--distribution", "-u", "--user", "--cd":
				if len(f) < 2 {
					return nil
				}
				f = f[2:]
			case "-e", "--exec", "--":
				return f[1:]
			default:
				return f
			}
		}
	}
	return f
}

// shellCommands splits a script into commands at unquoted ; | & and
// newlines, each as its words (see shellFields for quotes and expansions).
func shellCommands(s string) [][]string {
	var cmds [][]string
	var cur strings.Builder
	var q rune
	esc := false
	flush := func() {
		if f := shellFields(cur.String()); len(f) > 0 {
			cmds = append(cmds, f)
		}
		cur.Reset()
	}
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case esc:
			esc = false
		case q == 0 && r == '\\':
			esc = true
		case q != 0:
			if r == q {
				q = 0
			}
		case r == '\'' || r == '"':
			q = r
		case r == '&' && ((i > 0 && (rs[i-1] == '>' || rs[i-1] == '<')) || (i+1 < len(rs) && rs[i+1] == '>')):
			// 2>&1, >&2, &> : a redirection, not a separator
		case r == ';' || r == '|' || r == '&' || r == '\n':
			flush()
			continue
		}
		cur.WriteRune(r)
	}
	flush()
	return cmds
}
