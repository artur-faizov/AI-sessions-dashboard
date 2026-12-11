package claude

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// --- normalized transcript model ---

// claudeUsage is one response's usage. out includes think: Anthropic bills
// thinking as output; newer Claude Code transcripts also record its share
// (output_tokens_details.thinking_tokens), older ones leave think 0.
type claudeUsage struct{ in, out, cr, cw, think int64 }

func (u claudeUsage) nonzero() bool {
	return u.in != 0 || u.out != 0 || u.cr != 0 || u.cw != 0
}

func (u claudeUsage) max(o claudeUsage) claudeUsage {
	return claudeUsage{max(u.in, o.in), max(u.out, o.out), max(u.cr, o.cr), max(u.cw, o.cw), max(u.think, o.think)}
}

type claudeToolUse struct {
	id    string
	name  string
	input any
}

type claudeToolResult struct {
	id      string
	content string
	isErr   bool
}

type claudeMsg struct {
	mid         string // top-level line uuid
	role        string // "user" or "assistant"
	timeMS      int64
	endMS       int64 // first line of a request: timestamp of its last line
	usage       claudeUsage
	model       string
	hasUsage    bool
	human       string // real human text on user lines
	cmd         string // slash command a typed user line carries ("/commit", "/x args")
	meta        bool   // isMeta noise line
	injected    bool   // user line the harness wrote (see claudeInjected), or noise tags only
	txtBlk      bool   // user content array carries a real human text block
	imgBlk      bool   // user content array carries an image block
	texts       []string
	toolUses    []claudeToolUse
	toolResults []claudeToolResult
	// forkSrc is the session a fork copied this line from (its "forkedFrom");
	// the line repeats that session's history and is not new work.
	forkSrc string
}

const claudeTitleMaxRunes = 80

// claudeFile is a parsed transcript (main session or subagent).
type claudeFile struct {
	path       string
	messages   []*claudeMsg
	toolNames  map[string]string // tool_use id -> tool name
	toolInputs map[string]any    // tool_use id -> tool input
	title      string
	cwd        string
	firstMS    int64
	lastMS     int64
	// continuedIn names the session Claude Code continued this one under;
	// that transcript opens with a copy of this one's history.
	continuedIn string
	// apiReqs are the times of the file's "api-request" lines, one per API
	// request the thread sent. Claude Code writes them as it goes but may
	// hold the thread's user and assistant lines back for minutes and write
	// them later in one go; until then they are the only trace of the calls.
	apiReqs []int64
	// memo caches calls(): a parsed file never changes (a new mtime gets a
	// new parse). Copies made per scan (fork drop, join) start without one.
	memo *callsMemo
}

type callsMemo struct {
	once  sync.Once
	calls []provider.CallRec
}

// --- raw JSON shapes ---

type claudeRawLine struct {
	Type      string `json:"type"`
	UUID      string `json:"uuid"`
	RequestID string `json:"requestId"`
	// RequestRef ties an assistant line to the api-request that produced it.
	RequestRef string `json:"requestRef"`
	Timestamp  string `json:"timestamp"`
	Cwd        string `json:"cwd"`
	IsMeta     bool   `json:"isMeta"`
	// Origin is who wrote a user line: {"kind":"human"} for typed input;
	// "task-notification", "peer", "coordinator" for the harness. Older
	// transcripts carry none. PromptSource is "typed" or "queued" for human
	// input, "sdk" for SDK prompts, "system" for harness lines.
	Origin *struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	PromptSource string `json:"promptSource"`
	// IsCompactSummary marks the summary the harness writes as a user line
	// when it compacts the conversation ("This session is being continued
	// from a previous conversation…").
	IsCompactSummary bool   `json:"isCompactSummary"`
	AITitle          string `json:"aiTitle"`
	// ContinuedIn is set on a "continued-in" line.
	ContinuedIn string `json:"continuedInSessionId"`
	// ForkedFrom marks a line a fork (--fork-session, bb "thread fork") copied
	// from the source session; the copy gets a new uuid.
	ForkedFrom *struct {
		SessionID string `json:"sessionId"`
	} `json:"forkedFrom"`
	Message *claudeRawMsg `json:"message"`
}

type claudeRawMsg struct {
	Role    string          `json:"role"`
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
	Usage   *claudeRawUsage `json:"usage"`
}

type claudeRawUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	OutputTokensDetails      *struct {
		ThinkingTokens int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

func (u *claudeRawUsage) usage() claudeUsage {
	r := claudeUsage{in: u.InputTokens, out: u.OutputTokens, cr: u.CacheReadInputTokens, cw: u.CacheCreationInputTokens}
	if d := u.OutputTokensDetails; d != nil {
		r.think = min(max(0, d.ThinkingTokens), r.out)
	}
	return r
}

type claudeRawBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     any             `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// claudeAgentMeta is a subagent's <stem>.meta.json. A nested agent (launched
// by another subagent) names its launcher in ParentAgentID, without the
// "agent-" prefix of the file stem; older Claude Code versions omit it.
type claudeAgentMeta struct {
	AgentType     string `json:"agentType"`
	Description   string `json:"description"`
	ToolUseID     string `json:"toolUseId"`
	ParentAgentID string `json:"parentAgentId"`
}

// --- parsing ---

func claudeParseMS(ts string) int64 {
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		return t.UnixMilli()
	}
	return 0
}

var claudeNoisePrefixes = []string{
	"<system-reminder>", "<command-name>", "<command-message>", "<command-args>",
	"<local-command-caveat", "<local-command-stdout", "<bash-input>", "<bash-stdout>",
	"<bash-stderr>", "<task-notification>", "<agent-message",
	"Another Claude session sent a message:",
}

var (
	claudeCmdNameRe = regexp.MustCompile(`(?s)<command-name>(.*?)</command-name>`)
	claudeCmdArgsRe = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
)

// claudeCommand renders the slash command a user line carries as typed:
// "/name", plus " <args>" when it has arguments; withArgs reports the latter.
// It returns "" when the line carries no <command-name>.
func claudeCommand(t string) (cmd string, withArgs bool) {
	name := claudeCmdNameRe.FindStringSubmatch(t)
	if name == nil {
		return "", false
	}
	n := strings.TrimSpace(name[1])
	if n == "" {
		return "", false
	}
	if !strings.HasPrefix(n, "/") {
		n = "/" + n
	}
	if args := claudeCmdArgsRe.FindStringSubmatch(t); args != nil {
		if a := strings.TrimSpace(args[1]); a != "" {
			return n + " " + a, true
		}
	}
	return n, false
}

// claudeHumanText returns the real human text of a plain-string user content.
// A slash command with arguments (e.g. "/openspec-explore <question>") is
// human text; a bare one stays noise here, since local commands such as
// "/model" look the same. It becomes human text once the model answers it
// (see claudeParser.markSentCommand).
func claudeHumanText(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	if cmd, withArgs := claudeCommand(t); withArgs {
		return cmd
	}
	for _, p := range claudeNoisePrefixes {
		if strings.HasPrefix(t, p) {
			return ""
		}
	}
	return t
}

func claudeBlockContentString(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	out, _ := provider.Clip(v)
	return out
}

// claudeParser accumulates a transcript line by line. seen and seenReq carry
// the dedup state across lines, so an appended tail can be parsed continuing
// the same state instead of re-reading the whole file.
type claudeParser struct {
	f       *claudeFile
	seen    map[string]bool
	seenReq map[string]*claudeMsg
}

func newClaudeParser(path string) *claudeParser {
	return &claudeParser{
		f:       &claudeFile{path: path, toolNames: map[string]string{}, toolInputs: map[string]any{}},
		seen:    map[string]bool{},
		seenReq: map[string]*claudeMsg{},
	}
}

// apply parses one transcript line; malformed lines are skipped.
func (p *claudeParser) apply(line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return
	}
	var raw claudeRawLine
	if err := json.Unmarshal(line, &raw); err != nil {
		return
	}
	switch raw.Type {
	case "ai-title":
		if raw.AITitle != "" {
			p.f.title = raw.AITitle
		}
	case "continued-in":
		p.f.continuedIn = raw.ContinuedIn
	case "api-request":
		if ts := claudeParseMS(raw.Timestamp); ts > 0 {
			p.f.apiReqs = append(p.f.apiReqs, ts)
		}
	case "user", "assistant":
		p.applyMessage(&raw)
	}
	// other types are noise
}

// applyMessage records a user or assistant line as a message.
func (p *claudeParser) applyMessage(raw *claudeRawLine) {
	f := p.f
	if raw.Message == nil {
		return
	}
	ts := claudeParseMS(raw.Timestamp)
	if ts == 0 {
		return // no valid timestamp: skip silently
	}
	m := &claudeMsg{mid: raw.UUID, role: raw.Type, timeMS: ts}
	if raw.ForkedFrom != nil {
		m.forkSrc = raw.ForkedFrom.SessionID
	}
	if raw.Type == "assistant" && !p.applyAssistant(raw, m) {
		return
	}
	m.meta = raw.Type == "user" && raw.IsMeta
	m.injected = raw.Type == "user" && claudeInjected(raw)
	if raw.Cwd != "" && f.cwd == "" {
		f.cwd = raw.Cwd
	}
	if f.firstMS == 0 || ts < f.firstMS {
		f.firstMS = ts
	}
	if ts > f.lastMS {
		f.lastMS = ts
	}
	p.applyContent(raw, m)
	f.messages = append(f.messages, m)
	if m.role == "assistant" && m.model != "<synthetic>" {
		p.markSentCommand()
	}
}

// claudeHarnessOrigins are the origin kinds of user lines the harness writes:
// background-task notifications, messages from other sessions, coordinator
// hand-offs.
var claudeHarnessOrigins = map[string]bool{"task-notification": true, "peer": true, "coordinator": true}

// claudeInjected reports whether a user line's own fields say the harness
// wrote it rather than the human: a "system" prompt source, a known harness
// origin (see claudeHarnessOrigins) or a compaction summary. The content then
// does not matter: it may quote anything. An unknown origin kind falls back
// to the content rules, so a new kind of typed input still counts as human.
func claudeInjected(raw *claudeRawLine) bool {
	if raw.PromptSource == "system" || raw.IsCompactSummary {
		return true
	}
	return raw.Origin != nil && claudeHarnessOrigins[raw.Origin.Kind]
}

// markSentCommand runs when a model reply is appended: when the line that fed
// it (see claudeInputBefore) is a typed slash command without arguments, the
// command's expansion went to the model, so the command is human input and
// its text becomes the line's human text. Local commands (/model, /clear) get
// no model reply and stay noise.
func (p *claudeParser) markSentCommand() {
	ms := p.f.messages
	in := claudeInputBefore(ms, len(ms)-1)
	if in != nil && in.role == "user" && !in.meta && in.human == "" && in.cmd != "" {
		in.human = in.cmd
	}
}

// applyAssistant fills m's model and usage. It returns false when the line
// is a retry of a message already seen, which is dropped.
func (p *claudeParser) applyAssistant(raw *claudeRawLine, m *claudeMsg) bool {
	if raw.UUID != "" {
		if p.seen[raw.UUID] {
			return false // retry duplicate: keep first
		}
		p.seen[raw.UUID] = true
	}
	m.model = raw.Message.Model
	// One API request is written as multiple assistant lines (one per
	// content block), each repeating the usage block. Count usage once
	// per request, on its first line, to avoid overcounting. Early lines
	// may carry a partial streaming output count (e.g. 8 instead of 3020),
	// so keep the max of each field seen across the request's lines.
	if raw.RequestID != "" {
		if first := p.seenReq[raw.RequestID]; first != nil {
			first.endMS = max(first.endMS, m.timeMS)
			if u := raw.Message.Usage; u != nil {
				first.usage = first.usage.max(u.usage())
				first.hasUsage = first.usage.nonzero() && first.model != "<synthetic>"
			}
			return true
		}
		p.seenReq[raw.RequestID] = m
		m.endMS = m.timeMS
	}
	if u := raw.Message.Usage; u != nil {
		m.usage = u.usage()
		m.hasUsage = m.usage.nonzero() && m.model != "<synthetic>"
	}
	return true
}

// applyContent reads a message's content: a plain string or a block array.
func (p *claudeParser) applyContent(raw *claudeRawLine, m *claudeMsg) {
	content := raw.Message.Content
	if len(content) == 0 {
		return
	}
	var s string
	if json.Unmarshal(content, &s) == nil {
		if raw.Type == "user" && !raw.IsMeta && !m.injected {
			m.human = claudeHumanText(s)
			m.cmd, _ = claudeCommand(s)
			m.injected = m.human == "" && m.cmd == "" && strings.TrimSpace(s) != ""
		}
		if m.human == "" {
			m.texts = []string{s}
		}
		return
	}
	var blocks []claudeRawBlock
	if json.Unmarshal(content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		p.applyBlock(raw.Type == "user", b, m)
	}
}

// applyBlock adds one content block to m and indexes its tool calls by id.
func (p *claudeParser) applyBlock(user bool, b claudeRawBlock, m *claudeMsg) {
	switch b.Type {
	case "text":
		m.texts = append(m.texts, b.Text)
		if user && claudeHumanText(b.Text) != "" {
			m.txtBlk = true
		}
	case "image":
		if user {
			m.imgBlk = true
		}
	case "tool_use":
		m.toolUses = append(m.toolUses, claudeToolUse{id: b.ID, name: b.Name, input: b.Input})
		if b.ID != "" && b.Name != "" {
			p.f.toolNames[b.ID] = b.Name
		}
		if b.ID != "" {
			p.f.toolInputs[b.ID] = b.Input
		}
	case "tool_result":
		m.toolResults = append(m.toolResults, claudeToolResult{
			id:      b.ToolUseID,
			content: claudeBlockContentString(b.Content),
			isErr:   b.IsError,
		})
	}
}

// --- index over the projects dir ---

type claudeSession struct {
	id       string // session uuid or agent file stem
	file     *claudeFile
	dirHint  string // slug dir name, used when no cwd in the transcript
	isAgent  bool
	meta     claudeAgentMeta
	fsParent string // session-id dir the subagents/ dir nests under
	parent   string // resolved launcher: a session id, or an agent id when nested (subagents only)
}

type claudeIndex struct {
	toLoad   []pendingLoad // filled by the scan, emptied by loadAll
	sessions map[string]*claudeSession
	agents   map[string]*claudeSession
	merged   map[string]string // continued session id -> the id it is shown under
}

// canon maps a continued session's id to the session it is shown under.
func (idx *claudeIndex) canon(id string) string {
	if t, ok := idx.merged[id]; ok {
		return t
	}
	return id
}

func (idx *claudeIndex) lookup(id string) *claudeSession {
	if s, ok := idx.sessions[idx.canon(id)]; ok {
		return s
	}
	return idx.agents[id]
}

func (idx *claudeIndex) all() []*claudeSession {
	return append(slices.Collect(maps.Values(idx.sessions)), slices.Collect(maps.Values(idx.agents))...)
}

// scanIndex walks the root dir and parses every main and subagent transcript,
// reusing cached parses keyed by file mtime.
func (c *Provider) scanIndex() *claudeIndex {
	idx := &claudeIndex{
		sessions: map[string]*claudeSession{},
		agents:   map[string]*claudeSession{},
		merged:   map[string]string{},
	}
	slugDirs, err := os.ReadDir(c.root.Get())
	if err != nil {
		return idx
	}
	for _, slug := range slugDirs {
		if !slug.IsDir() {
			continue
		}
		slugPath := filepath.Join(c.root.Get(), slug.Name())
		entries, err := os.ReadDir(slugPath)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				sub := filepath.Join(slugPath, e.Name(), "subagents")
				c.scanAgentDir(idx, sub, slug.Name(), e.Name())
				continue
			}
			if !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			sid := strings.TrimSuffix(e.Name(), ".jsonl")
			s := &claudeSession{id: sid, dirHint: slug.Name()}
			idx.sessions[sid] = s
			idx.toLoad = append(idx.toLoad, pendingLoad{s, filepath.Join(slugPath, e.Name())})
		}
	}
	c.loadAll(idx.toLoad)
	idx.toLoad = nil
	idx.mergeContinued()
	idx.dropForkCopies()
	for _, a := range idx.agents {
		a.fsParent = idx.canon(a.fsParent)
		a.parent = idx.resolveAgentParent(a)
	}
	// Break any cycle (corrupt meta: agents naming each other as launcher) by
	// hanging the agents caught in it off their session, so every parent
	// chain ends at a session.
	for _, a := range idx.agents {
		seen := map[string]bool{a.id: true}
		for p := idx.agents[a.parent]; p != nil; p = idx.agents[p.parent] {
			if seen[p.id] {
				a.parent = a.fsParent
				break
			}
			seen[p.id] = true
		}
	}
	return idx
}

// mergeContinued shows a session Claude Code continued under a new id as one
// session under the latest id: the transcripts of the chain are joined, and
// the history each one copies from the one before is counted once.
func (idx *claudeIndex) mergeContinued() {
	prev := map[string]*claudeSession{} // session -> the one continued in it
	for id, s := range idx.sessions {
		if t := s.file.continuedIn; t != "" && t != id && idx.sessions[t] != nil {
			prev[t] = s
		}
	}
	// Walk back from each chain's latest session (one not continued itself);
	// a loop of corrupt markers has no latest one and stays apart.
	for id, last := range idx.sessions {
		if prev[id] == nil || last.file.continuedIn != "" && idx.sessions[last.file.continuedIn] != nil {
			continue
		}
		files := []*claudeFile{last.file}
		for p := prev[id]; p != nil && p != last; p = prev[p.id] {
			if _, done := idx.merged[p.id]; done {
				break
			}
			idx.merged[p.id] = id
			files = append([]*claudeFile{p.file}, files...)
		}
		last.file = joinClaudeFiles(files)
	}
	for old := range idx.merged {
		delete(idx.sessions, old)
	}
}

// dropForkCopies removes from each forked session the history it copied from
// a source session that is still on disk, so those calls are counted once,
// under the source. With the source gone the copies are the only record and
// stay. The cached parses are left untouched.
func (idx *claudeIndex) dropForkCopies() {
	for id, s := range idx.sessions {
		f := s.file
		drop := func(m *claudeMsg) bool {
			src := idx.canon(m.forkSrc)
			return m.forkSrc != "" && src != id && idx.sessions[src] != nil
		}
		if !slices.ContainsFunc(f.messages, drop) {
			continue
		}
		c := *f
		c.memo = nil
		c.messages = nil
		c.firstMS = 0
		for _, m := range f.messages {
			if drop(m) {
				continue
			}
			c.messages = append(c.messages, m)
			if c.firstMS == 0 || m.timeMS < c.firstMS {
				c.firstMS = m.timeMS
			}
		}
		if c.firstMS == 0 {
			c.firstMS = f.firstMS
		}
		s.file = &c
	}
}

// joinClaudeFiles joins the transcripts of one continued conversation, oldest
// first, skipping lines a later transcript copied from an earlier one. The
// cached parses are left untouched.
func joinClaudeFiles(fs []*claudeFile) *claudeFile {
	j := &claudeFile{path: fs[0].path, toolNames: map[string]string{}, toolInputs: map[string]any{}}
	seen := map[string]bool{}
	for _, f := range fs {
		for _, m := range f.messages {
			if m.mid != "" {
				if seen[m.mid] {
					continue
				}
				seen[m.mid] = true
			}
			j.messages = append(j.messages, m)
		}
		maps.Copy(j.toolNames, f.toolNames)
		maps.Copy(j.toolInputs, f.toolInputs)
		if f.title != "" {
			j.title = f.title
		}
		if j.cwd == "" {
			j.cwd = f.cwd
		}
		if f.firstMS > 0 && (j.firstMS == 0 || f.firstMS < j.firstMS) {
			j.firstMS = f.firstMS
		}
		j.lastMS = max(j.lastMS, f.lastMS)
	}
	return j
}

func (c *Provider) scanAgentDir(idx *claudeIndex, sub, slug, parentSID string) {
	entries, err := os.ReadDir(sub)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), ".jsonl")
		metaPath := filepath.Join(sub, stem+".meta.json")
		var meta claudeAgentMeta
		if data, err := os.ReadFile(metaPath); err == nil {
			_ = json.Unmarshal(data, &meta)
		}
		s := &claudeSession{
			id:       stem,
			dirHint:  slug,
			isAgent:  true,
			meta:     meta,
			fsParent: parentSID,
		}
		idx.agents[stem] = s
		idx.toLoad = append(idx.toLoad, pendingLoad{s, filepath.Join(sub, e.Name())})
	}
}

// resolveAgentParent finds the transcript that launched a subagent: the agent
// its meta names as launcher, else the main transcript holding the launching
// tool_use, else an agent transcript holding it (a nested agent from before
// parentAgentId), else the filesystem nesting (the session-id dir). Agents of
// every depth sit in their session's one subagents/ dir.
func (idx *claudeIndex) resolveAgentParent(a *claudeSession) string {
	if pid := a.meta.ParentAgentID; pid != "" {
		if p, ok := idx.agents["agent-"+pid]; ok && p != a {
			return p.id
		}
	}
	if id := a.meta.ToolUseID; id != "" {
		// A resumed session copies its history, launch lines included, so the
		// session whose dir holds the agent comes first.
		if s, ok := idx.sessions[a.fsParent]; ok {
			if _, ok := s.file.toolNames[id]; ok {
				return s.id
			}
		}
		if s := claudeLauncher(idx.sessions, id, func(*claudeSession) bool { return true }); s != nil {
			return s.id
		}
		// A fork's transcript repeats its own launch, so the agent itself
		// never counts as its launcher.
		if s := claudeLauncher(idx.agents, id, func(s *claudeSession) bool {
			return s != a && s.fsParent == a.fsParent
		}); s != nil {
			return s.id
		}
	}
	return a.fsParent
}

// claudeLauncher picks, among the transcripts that pass ok, the one holding
// tool_use id. Several may hold it (copied history): the earliest started
// wins, then the lowest id, so the choice does not depend on map order.
func claudeLauncher(ss map[string]*claudeSession, id string, ok func(*claudeSession) bool) *claudeSession {
	var best *claudeSession
	for _, s := range ss {
		if _, has := s.file.toolNames[id]; !has || !ok(s) {
			continue
		}
		if best == nil || s.file.firstMS < best.file.firstMS ||
			(s.file.firstMS == best.file.firstMS && s.id < best.id) {
			best = s
		}
	}
	return best
}

// pendingLoad is a transcript found by a scan, parsed once the scan is done.
type pendingLoad struct {
	s    *claudeSession
	path string
}

// loadAll parses the scanned transcripts on one worker per CPU. Each path
// is loaded by exactly one worker, so the per-file parser state is never
// shared; only the cache map is, under cacheMu. Called with c.mu held.
func (c *Provider) loadAll(jobs []pendingLoad) {
	workers := min(runtime.NumCPU(), len(jobs))
	if workers <= 1 {
		for _, j := range jobs {
			j.s.file = c.loadFile(j.path)
		}
		return
	}
	next := make(chan pendingLoad)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for j := range next {
				j.s.file = c.loadFile(j.path)
			}
		})
	}
	for _, j := range jobs {
		next <- j
	}
	close(next)
	wg.Wait()
}

// loadFile parses a transcript, caching by file identity and parsing only the
// newly appended tail; a truncated or rewritten file is re-parsed from the
// start. An unterminated trailing line stays at offset until its newline
// arrives. Called with c.mu held; safe to run for different paths at once.
func (c *Provider) loadFile(path string) *claudeFile {
	info, err := os.Stat(path)
	if err != nil {
		return &claudeFile{path: path, toolNames: map[string]string{}}
	}
	c.cacheMu.Lock()
	if c.cache == nil {
		c.cache = map[string]cachedFile{}
	}
	cf := c.cache[path]
	c.cacheMu.Unlock()
	switch {
	case provider.FileReplaced(path, cf.info, info, cf.offset, cf.mark):
		cf = cachedFile{p: newClaudeParser(path)}
	case provider.FileUnchanged(cf.info, info):
		return cf.p.f
	}
	prev := cf.offset
	cf.offset = provider.TailFile(path, cf.offset, cf.p.apply)
	if cf.offset != prev || cf.p.f.memo == nil {
		cf.p.f.memo = &callsMemo{} // new lines: calls() is recomputed once
	}
	cf.mark = provider.ReadMark(path, cf.offset)
	cf.info = info
	c.cacheMu.Lock()
	c.cache[path] = cf
	c.cacheMu.Unlock()
	return cf.p.f
}

func (c *Provider) findSessionFile(sid string) *claudeFile {
	if s := c.scanIndex().lookup(sid); s != nil {
		return s.file
	}
	return nil
}

// --- per-file derived data ---

// humanTrig classifies the human input a user line carries: plain-string text
// (text), an AskUserQuestion tool result (question), an ExitPlanMode tool
// result (approval), or an image-only content array (image). Assistant
// messages, tool outputs, isMeta noise lines and lines the harness injected
// (task notifications, see claudeMsg.injected) are never human triggers.
func (f *claudeFile) humanTrig(m *claudeMsg) provider.Trig {
	if m == nil || m.role != "user" || m.meta {
		return provider.TrigNone
	}
	if m.human != "" {
		return provider.TrigText
	}
	for _, tr := range m.toolResults {
		switch f.toolNames[tr.id] {
		case "AskUserQuestion":
			return provider.TrigQuestion
		case "ExitPlanMode":
			return provider.TrigApproval
		}
	}
	if m.imgBlk && !m.txtBlk && !m.injected {
		return provider.TrigImage
	}
	return provider.TrigNone
}

// pendingHuman is when the human sent input that no recorded call answers yet
// (the transcript ends with it after the last call), 0 when none.
func (f *claudeFile) pendingHuman() int64 {
	var t int64
	for i := len(f.messages) - 1; i >= 0; i-- {
		m := f.messages[i]
		if m.role == "assistant" && m.hasUsage {
			return t // the first human input after the last call
		}
		if f.humanTrig(m) != provider.TrigNone {
			t = m.timeMS
		}
	}
	return 0 // no call yet: nothing to wait after
}

// asksHuman reports whether an assistant line calls AskUserQuestion.
func (m *claudeMsg) asksHuman() bool {
	return slices.ContainsFunc(m.toolUses, func(tu claudeToolUse) bool { return provider.IsAskTool(tu.name) })
}

// calls returns the file's AI calls; the result is shared, do not modify it.
func (f *claudeFile) calls() []provider.CallRec {
	if f.memo == nil {
		return f.buildCalls()
	}
	f.memo.once.Do(func() { f.memo.calls = f.buildCalls() })
	return f.memo.calls
}

func (f *claudeFile) buildCalls() []provider.CallRec {
	calls := []provider.CallRec{}
	var lastIn *claudeMsg // lastIn: last line not written by the assistant
	// A request spans several assistant lines (one per content block) and
	// only its first line carries usage, so a question on a later line still
	// belongs to the last call. A call also asks when it ends the turn (a
	// human message or the transcript end follows) with a question in its text.
	last := -1
	var texts []string
	endTurn := func() {
		if last >= 0 && provider.AsksInText(texts) {
			calls[last].Ask = true
		}
	}
	for i, m := range f.messages {
		if m.role == "user" && !m.meta {
			if t := f.humanTrig(m); t == provider.TrigText || t == provider.TrigImage {
				endTurn()
			}
			last, texts = -1, nil
		}
		if m.role == "assistant" && m.hasUsage {
			// The request runs from the last input line (user text or tool
			// result) to the last line of its streamed response.
			var dur, end int64
			if lastIn != nil && m.endMS > lastIn.timeMS {
				dur, end = m.endMS-lastIn.timeMS, m.endMS
			}
			calls = append(calls, provider.CallRec{
				Mid: m.mid, Time: m.timeMS,
				In: m.usage.in, Cr: m.usage.cr, Cw: m.usage.cw,
				Out: m.usage.out - m.usage.think, Reason: m.usage.think,
				Ctx:   m.usage.in + m.usage.cr + m.usage.cw,
				Hu:    f.humanTrig(f.inputBefore(i)),
				Model: m.model, Dur: dur, End: end,
			})
			last, texts = len(calls)-1, nil
		}
		if m.role == "assistant" && last >= 0 {
			texts = append(texts, m.texts...)
			if m.asksHuman() {
				calls[last].Ask = true
			}
		}
		if m.role != "assistant" {
			lastIn = m
		}
	}
	endTurn()
	return calls
}

// issuers maps tool_use id -> the AI call (its first line's mid) whose
// response carried that tool_use. A request spans several assistant lines and
// only the first carries usage, so later lines belong to the last call.
func (f *claudeFile) issuers() map[string]string {
	out := map[string]string{}
	cur := ""
	for _, m := range f.messages {
		if m.role != "assistant" {
			continue
		}
		if m.hasUsage {
			cur = m.mid
		}
		for _, tu := range m.toolUses {
			out[tu.id] = cur
		}
	}
	return out
}

// openToolUses lists the tool_use ids that have no tool_result yet.
func (f *claudeFile) openToolUses() map[string]bool {
	open := map[string]bool{}
	for _, m := range f.messages {
		for _, tu := range m.toolUses {
			open[tu.id] = true
		}
		if m.role == "user" {
			for _, tr := range m.toolResults {
				delete(open, tr.id)
			}
		}
	}
	return open
}

// segments lists the spans a transcript spent in tools and waiting for the
// human, from a tool_use line to its tool_result line. Subagent launches are
// left out: the launch returns at once, the run itself is a child transcript.
// When the session is live (nowMS > 0), a tool_use still without its
// tool_result is running and its span ends at nowMS.
func (f *claudeFile) segments(nowMS int64) []provider.Seg {
	segs := []provider.Seg{}
	starts := map[string]int64{}
	inputs := map[string]any{}
	var open []string
	mids := f.issuers()
	add := func(id string, end int64, isErr bool, out any) {
		st := starts[id]
		if end <= st {
			return
		}
		name := f.toolNames[id]
		kind := provider.SegTool
		switch name {
		case "AskUserQuestion", "ExitPlanMode":
			kind = provider.SegHuman
		case "Agent", "Task":
			return
		}
		segs = append(segs, provider.Seg{
			Kind: kind, Start: st, End: end,
			Mid: mids[id], Name: name, Err: isErr, Run: out == nil,
			Input:  provider.ToolInput(inputs[id]),
			Output: provider.ToolOutput(out),
		})
	}
	for _, m := range f.messages {
		for _, tu := range m.toolUses {
			starts[tu.id] = m.timeMS
			inputs[tu.id] = tu.input
			open = append(open, tu.id)
		}
		if m.role != "user" {
			continue
		}
		for _, tr := range m.toolResults {
			if _, ok := starts[tr.id]; !ok {
				continue
			}
			add(tr.id, m.timeMS, tr.isErr, tr.content)
			delete(starts, tr.id)
		}
	}
	if nowMS > 0 {
		for _, id := range open {
			if _, ok := starts[id]; ok {
				add(id, nowMS, false, nil)
			}
		}
	}
	return append(segs, f.pendingSegs(nowMS)...)
}

// pendingSegs covers the time of API requests whose user and assistant lines
// Claude Code has not written yet (see apiReqs): each request after the last
// written line runs until the next one, the last until nowMS when the session
// is live. They are AI spans with no call, so they show on the chart only and
// go away once the held-back lines are written.
func (f *claudeFile) pendingSegs(nowMS int64) []provider.Seg {
	var reqs []int64
	for _, t := range f.apiReqs {
		if t > f.lastMS {
			reqs = append(reqs, t)
		}
	}
	slices.Sort(reqs)
	var segs []provider.Seg
	for i, st := range reqs {
		end := nowMS
		if i+1 < len(reqs) {
			end = reqs[i+1]
		}
		if end > st {
			segs = append(segs, provider.Seg{
				Kind: provider.SegAI, Start: st, End: end,
				Name: "API request (transcript not written yet)", Run: i+1 == len(reqs),
			})
		}
	}
	return segs
}

func (f *claudeFile) prompt() []string {
	texts := []string{}
	total := 0
	for _, m := range f.messages {
		if m.role == "user" && m.human != "" {
			texts = append(texts, m.human)
			if total += len([]rune(m.human)); total > 20000 {
				break
			}
		}
	}
	return texts
}

// promptTitle derives a fallback title from the first human prompt: its first
// non-empty line, clipped to claudeTitleMaxRunes. Empty when there is none.
func (f *claudeFile) promptTitle() string {
	for _, m := range f.messages {
		if m.role != "user" || m.human == "" {
			continue
		}
		for _, line := range strings.Split(m.human, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if r := []rune(line); len(r) > claudeTitleMaxRunes {
				line = string(r[:claudeTitleMaxRunes]) + "…"
			}
			return line
		}
	}
	return ""
}

func (f *claudeFile) stats() (in, out, reason, cr, cw, maxctx int64, model string, beats []provider.Beat, byModel map[string]*provider.SubtreeSums) {
	byModel = map[string]*provider.SubtreeSums{}
	var lastIn *claudeMsg // the request goes out right after the last input line
	for _, m := range f.messages {
		if m.role != "assistant" {
			lastIn = m
			continue
		}
		if !m.hasUsage {
			continue
		}
		in += m.usage.in
		out += m.usage.out - m.usage.think
		reason += m.usage.think
		cr += m.usage.cr
		cw += m.usage.cw
		if ctx := m.usage.in + m.usage.cr + m.usage.cw; ctx > maxctx {
			maxctx = ctx
		}
		if m.model != "" {
			model = m.model
		}
		provider.ByModelAdd(byModel, m.model, &provider.SubtreeSums{
			In: m.usage.in, Out: m.usage.out - m.usage.think, Reason: m.usage.think,
			Cr: m.usage.cr, Cw: m.usage.cw,
		})
		b := provider.Beat{m.timeMS, max(m.endMS, m.timeMS)}
		if lastIn != nil && lastIn.timeMS < b[0] {
			b[0] = lastIn.timeMS
		}
		beats = append(beats, b)
	}
	return in, out, reason, cr, cw, maxctx, model, beats, byModel
}

// inputBefore is the line that fed the call starting at messages[i], nil for
// the first line. A slash command writes its expansion as isMeta lines right
// after the typed prompt, so those are skipped back to the prompt. The call's
// Hu and its trigger case and parts all read the same line.
func (f *claudeFile) inputBefore(i int) *claudeMsg {
	return claudeInputBefore(f.messages, i)
}

func claudeInputBefore(ms []*claudeMsg, i int) *claudeMsg {
	if i <= 0 || i >= len(ms) {
		return nil
	}
	j := i - 1
	for j > 0 && ms[j].role == "user" && ms[j].meta && ms[j-1].role == "user" {
		j--
	}
	return ms[j]
}

// trigger builds the trigger response for a call mid, reporting ok=false when
// the mid is not in this transcript.
func (f *claudeFile) trigger(mid string) (*provider.TriggerResp, bool) {
	for i, m := range f.messages {
		if m.mid != mid {
			continue
		}
		res := &provider.TriggerResp{Case: "start", Parts: []any{}, Reply: f.reply(i)}
		if i == 0 {
			return res, true
		}
		// show a slash command's typed prompt rather than its empty expansion
		prev := f.inputBefore(i)
		res.Time = prev.timeMS
		if prev.role == "user" {
			res.Case, res.Parts = "user", f.userParts(prev)
			// Tool results are written as user lines too, and so are the
			// harness's own lines (task notifications, isMeta hand-backs);
			// when the line carries no human input, the call continues the
			// AI's own work, as its Hu says.
			if f.humanTrig(prev) == provider.TrigNone && prev.human == "" {
				if len(prev.toolResults) > 0 {
					res.Case = "assistant"
				} else if prev.injected || prev.meta {
					res.Case, res.Parts = "assistant", f.injectedParts(i)
				}
			}
		} else {
			res.Case, res.Parts = "assistant", f.assistantParts(prev)
		}
		return res, true
	}
	return nil, false
}

// reply collects what the call starting at messages[i] showed the human: the
// text and AskUserQuestion blocks of its request lines (the call's line and
// the usage-less lines after it), or nil when there are none.
func (f *claudeFile) reply(i int) []any {
	var parts []any
	for j := i; j < len(f.messages); j++ {
		m := f.messages[j]
		if m.role != "assistant" || (j > i && m.hasUsage) {
			break
		}
		for _, txt := range m.texts {
			if strings.TrimSpace(txt) == "" {
				continue
			}
			parts = append(parts, provider.TextPart(txt))
		}
		for _, tu := range m.toolUses {
			if provider.IsAskTool(tu.name) {
				parts = append(parts, provider.ToolPart(tu.name, nil, tu.input, nil))
			}
		}
	}
	return parts
}

func (f *claudeFile) userParts(m *claudeMsg) []any {
	parts := []any{}
	if m.human != "" {
		parts = append(parts, provider.TextPart(m.human))
	}
	for _, tr := range m.toolResults {
		tool := f.toolNames[tr.id]
		if tool == "" {
			tool = "tool"
		}
		parts = append(parts, provider.ToolPart(tool, nil, provider.InputText(f.toolInputs[tr.id]), tr.content))
	}
	for _, tu := range m.toolUses {
		parts = append(parts, provider.ToolPart(tu.name, nil, tu.input, nil))
	}
	return parts
}

// injectedParts are the texts of the harness lines (task notifications,
// isMeta hand-backs and reminders) written right before the call starting at
// messages[i], in order.
func (f *claudeFile) injectedParts(i int) []any {
	k := i
	for k > 0 {
		m := f.messages[k-1]
		if m.role != "user" || !(m.meta || m.injected) || len(m.toolResults) > 0 || f.humanTrig(m) != provider.TrigNone {
			break
		}
		k--
	}
	parts := []any{}
	for _, m := range f.messages[k:i] {
		for _, txt := range m.texts {
			if strings.TrimSpace(txt) != "" {
				parts = append(parts, provider.TextPart(txt))
			}
		}
	}
	return parts
}

func (f *claudeFile) assistantParts(m *claudeMsg) []any {
	parts := []any{}
	for _, txt := range m.texts {
		if txt == "" {
			continue
		}
		parts = append(parts, provider.TextPart(txt))
	}
	for _, tu := range m.toolUses {
		parts = append(parts, provider.ToolPart(tu.name, nil, tu.input, nil))
	}
	return parts
}

// --- tree assembly ---

func (c *Provider) claudeTree(nowMS, beatsFrom int64) ([]*provider.SessionNode, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	idx := c.scanIndex()
	nodes := map[string]*provider.SessionNode{}
	launched := map[string][]*claudeSession{} // parent id -> its subagents
	for _, a := range idx.agents {
		launched[a.parent] = append(launched[a.parent], a)
	}
	// Subagents nest under their launcher at any depth, walked down from the
	// session; one whose chain does not reach a shown session is an orphan
	// and is skipped.
	var attach func(parent *provider.SessionNode)
	attach = func(parent *provider.SessionNode) {
		for _, a := range launched[parent.ID] {
			n := claudeNode(a, parent.ID, nowMS)
			// group with the parent's project even if the agent ran in a subdir
			n.Dir = parent.Dir
			nodes[a.id] = n
			parent.Children = append(parent.Children, n)
			attach(n)
		}
	}
	for sid, s := range idx.sessions {
		if s.file.title == "" && s.file.promptTitle() == "" {
			continue // no user request (opened and closed): hide
		}
		n := claudeNode(s, nil, nowMS)
		nodes[sid] = n
		attach(n)
	}

	roots := []*provider.SessionNode{}
	for _, n := range nodes {
		if n.Parent == nil {
			roots = append(roots, n)
		}
	}

	provider.DropClosed(roots, provider.ProcDirs("claude"))
	live := c.liveStatuses()
	for _, r := range roots {
		if l, ok := live[r.ID]; ok && r.Active {
			r.State = liveState(l, idx.lookup(r.ID).file)
		}
	}
	for id, n := range nodes {
		if provider.WantBeats(n, beatsFrom) {
			f := idx.lookup(id).file
			_, _, _, _, _, _, _, beats, _ := f.stats()
			slices.SortFunc(beats, func(a, b provider.Beat) int { return cmp.Compare(a[0], b[0]) })
			// A busy session whose transcript ends on an input line has its
			// next request in flight.
			if k := len(f.messages); n.State == provider.StateBusy && k > 0 && f.messages[k-1].role != "assistant" {
				beats = append(beats, provider.Beat{f.messages[k-1].timeMS, 0})
			}
			n.Beats = append([]provider.Beat{}, beats...)
		}
	}

	provider.FillActiveAll(roots, func(n *provider.SessionNode) provider.ActivityInput {
		f := idx.lookup(n.ID).file
		return provider.ActivityInput{Calls: f.calls(), Pending: f.pendingHuman()}
	})
	for _, r := range roots {
		provider.FillSubtree(r, provider.SortNodes)
	}
	provider.SortNodes(roots)
	return roots, nil
}

func claudeNode(s *claudeSession, parent any, nowMS int64) *provider.SessionNode {
	in, out, reason, cr, cw, maxctx, model, _, byModel := s.file.stats()
	var modelV any
	if model != "" {
		modelV = model
	}
	updated := s.file.lastMS
	n := &provider.SessionNode{
		ID:       s.id,
		Parent:   parent,
		Title:    s.file.title,
		Model:    modelV,
		Dir:      cmp.Or(s.file.cwd, s.dirHint),
		MaxCtx:   maxctx,
		In:       in,
		Out:      out,
		Reason:   reason,
		Cr:       cr,
		Cw:       cw,
		Created:  s.file.firstMS,
		Updated:  updated,
		Active:   updated > 0 && nowMS-updated < provider.ActiveWindowMS,
		Dur:      max(updated-s.file.firstMS, 0),
		Beats:    []provider.Beat{},
		Children: []*provider.SessionNode{},
		ByModel:  byModel,
		Source:   "claude",
	}
	n.StartCtx = provider.StartCtx(s.file.calls())
	if s.isAgent {
		agent := cmp.Or(s.meta.AgentType, "tool")
		n.Agent = agent
		n.Title = cmp.Or(n.Title, s.meta.Description, agent)
	}
	n.Title = cmp.Or(n.Title, s.file.promptTitle(), "(untitled)")
	return n
}
