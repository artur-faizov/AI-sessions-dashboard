package copilot

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// --- per-session model ---

type itemKind int

const (
	kindUser itemKind = iota
	kindAssistant
	kindTool
)

// item is one entry of an agent stream, in file order.
type item struct {
	kind   itemKind
	timeMS int64

	// user; assistant reply text
	text  string
	human bool // typed by the user (not skill/system-injected)

	// assistant
	mid       string
	apiCallID string
	model     string
	outTokens int64

	// tool execution (completed)
	toolName string
	toolIn   any
	toolOut  any
	status   string
}

// stream is the ordered event history of the root ("" key) or one subagent.
type stream struct {
	items          []*item
	firstMS        int64
	lastMS         int64
	lastModel      string
	assistantCount int
}

func (st *stream) touch(ms int64) {
	provider.TouchMS(ms, &st.firstMS, &st.lastMS)
}

type subagent struct {
	id          string // toolCallId of the starting task call (== agentId of its events)
	parent      string // agentId of the requesting stream; "" = root session
	name        string
	displayName string
	model       string
	startMS     int64
	endMS       int64
	durationMS  int64
	completed   bool
}

// shutdownUsage is one session.shutdown event summed over its models.
type shutdownUsage struct {
	in, out, cr, cw, reason int64
}

type taskRequest struct {
	owner       string // agentId of the assistant message that requested it
	description string
	prompt      string
}

// session is a parsed events.jsonl plus workspace.yaml.
type session struct {
	id         string
	dir        string
	ws         workspace
	startCwd   string
	startModel string
	startMS    int64
	firstMS    int64
	lastMS     int64

	streams   map[string]*stream
	subagents map[string]*subagent
	order     []string // subagent ids in start order
	shutdowns []shutdownUsage
	tasks     map[string]*taskRequest // toolCallId -> requesting call info
	mids      map[string]midRef
	apiIDs    map[string]midRef // apiCallId -> first assistant item with it
}

type midRef struct {
	agent string
	index int
}

func newSession(id, dir string) *session {
	return &session{
		id:        id,
		dir:       dir,
		streams:   map[string]*stream{"": {}},
		subagents: map[string]*subagent{},
		tasks:     map[string]*taskRequest{},
		mids:      map[string]midRef{},
		apiIDs:    map[string]midRef{},
	}
}

func (s *session) stream(agentID string) *stream {
	st, ok := s.streams[agentID]
	if !ok {
		st = &stream{}
		s.streams[agentID] = st
	}
	return st
}

// --- raw JSON shapes ---

type rawEvent struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	ParentID  *string         `json:"parentId"`
	Timestamp string          `json:"timestamp"`
	AgentID   string          `json:"agentId"`
	Data      json.RawMessage `json:"data"`
}

type rawSessionStart struct {
	StartTime     string `json:"startTime"`
	SelectedModel string `json:"selectedModel"`
	Context       struct {
		Cwd string `json:"cwd"`
	} `json:"context"`
}

type rawUserMessage struct {
	Content string `json:"content"`
	Source  string `json:"source"`
}

type rawToolRequest struct {
	ToolCallID string          `json:"toolCallId"`
	Name       string          `json:"name"`
	Arguments  json.RawMessage `json:"arguments"`
}

type rawAssistantMessage struct {
	MessageID    string           `json:"messageId"`
	APICallID    string           `json:"apiCallId"`
	Model        string           `json:"model"`
	Content      string           `json:"content"`
	OutputTokens int64            `json:"outputTokens"`
	ToolRequests []rawToolRequest `json:"toolRequests"`
}

type rawToolStart struct {
	ToolCallID string `json:"toolCallId"`
	ToolName   string `json:"toolName"`
	Arguments  any    `json:"arguments"`
}

type rawToolComplete struct {
	ToolCallID string `json:"toolCallId"`
	Success    *bool  `json:"success"`
	Result     *struct {
		Content any `json:"content"`
	} `json:"result"`
	Error any `json:"error"`
}

type rawSubagent struct {
	ToolCallID       string `json:"toolCallId"`
	AgentName        string `json:"agentName"`
	AgentDisplayName string `json:"agentDisplayName"`
	Model            string `json:"model"`
	DurationMS       int64  `json:"durationMs"`
}

type rawTokenCount struct {
	TokenCount int64 `json:"tokenCount"`
}

type rawTokenDetails struct {
	Input *rawTokenCount `json:"input"`
}

type rawShutdown struct {
	ModelMetrics map[string]struct {
		Usage struct {
			OutputTokens     int64 `json:"outputTokens"`
			CacheReadTokens  int64 `json:"cacheReadTokens"`
			CacheWriteTokens int64 `json:"cacheWriteTokens"`
			ReasoningTokens  int64 `json:"reasoningTokens"`
		} `json:"usage"`
		TokenDetails rawTokenDetails `json:"tokenDetails"`
	} `json:"modelMetrics"`
}

// --- parsing ---

func parseMS(ts string) int64 { return provider.ParseMS(ts) }

func (s *session) apply(line []byte, pending map[string]*rawToolStart) {
	var ev rawEvent
	if json.Unmarshal(line, &ev) != nil || ev.Type == "" {
		return
	}
	ts := parseMS(ev.Timestamp)
	provider.TouchMS(ts, &s.firstMS, &s.lastMS)
	switch ev.Type {
	case "session.start":
		s.onSessionStart(&ev)
	case "user.message":
		s.onUserMessage(&ev, ts)
	case "assistant.message":
		s.onAssistantMessage(&ev, ts)
	case "tool.execution_start":
		s.onToolStart(&ev, ts, pending)
	case "tool.execution_complete":
		s.onToolComplete(&ev, ts, pending)
	case "subagent.started":
		s.onSubagentStarted(&ev, ts)
	case "subagent.completed":
		s.onSubagentCompleted(&ev, ts)
	case "session.shutdown":
		s.onShutdown(&ev)
	}
}

func (s *session) onSessionStart(ev *rawEvent) {
	var d rawSessionStart
	if json.Unmarshal(ev.Data, &d) != nil {
		return
	}
	if s.startCwd == "" {
		s.startCwd = d.Context.Cwd
	}
	if s.startModel == "" {
		s.startModel = d.SelectedModel
	}
	if s.startMS == 0 {
		s.startMS = parseMS(d.StartTime)
	}
}

func (s *session) onUserMessage(ev *rawEvent, ts int64) {
	var d rawUserMessage
	if json.Unmarshal(ev.Data, &d) != nil {
		return
	}
	st := s.stream(ev.AgentID)
	st.touch(ts)
	st.items = append(st.items, &item{
		kind: kindUser, timeMS: ts, text: d.Content,
		human: d.Source == "" && strings.TrimSpace(d.Content) != "",
	})
}

func (s *session) onAssistantMessage(ev *rawEvent, ts int64) {
	var d rawAssistantMessage
	if json.Unmarshal(ev.Data, &d) != nil {
		return
	}
	st := s.stream(ev.AgentID)
	st.touch(ts)
	mid := d.MessageID
	if mid == "" {
		mid = ev.ID
	}
	st.items = append(st.items, &item{
		kind: kindAssistant, timeMS: ts, mid: mid, apiCallID: d.APICallID, model: d.Model, outTokens: d.OutputTokens,
		text: d.Content,
	})
	st.assistantCount++
	if d.Model != "" {
		st.lastModel = d.Model
	}
	ref := midRef{agent: ev.AgentID, index: len(st.items) - 1}
	if mid != "" {
		s.mids[mid] = ref
	}
	if d.APICallID != "" {
		if _, dup := s.apiIDs[d.APICallID]; !dup {
			s.apiIDs[d.APICallID] = ref
		}
	}
	s.recordTasks(ev.AgentID, d.ToolRequests)
}

// recordTasks remembers which agent requested each tool call, with the task
// description and prompt when the call starts a subagent.
func (s *session) recordTasks(owner string, reqs []rawToolRequest) {
	for _, tr := range reqs {
		if tr.ToolCallID == "" {
			continue
		}
		t := &taskRequest{owner: owner}
		var args struct {
			Description string `json:"description"`
			Prompt      string `json:"prompt"`
		}
		if json.Unmarshal(tr.Arguments, &args) == nil {
			t.description, t.prompt = args.Description, args.Prompt
		}
		s.tasks[tr.ToolCallID] = t
	}
}

func (s *session) onToolStart(ev *rawEvent, ts int64, pending map[string]*rawToolStart) {
	var d rawToolStart
	if json.Unmarshal(ev.Data, &d) == nil && d.ToolCallID != "" {
		pending[d.ToolCallID] = &d
		if _, ok := s.tasks[d.ToolCallID]; !ok {
			s.tasks[d.ToolCallID] = &taskRequest{owner: ev.AgentID}
		}
	}
	s.stream(ev.AgentID).touch(ts)
}

func (s *session) onToolComplete(ev *rawEvent, ts int64, pending map[string]*rawToolStart) {
	var d rawToolComplete
	if json.Unmarshal(ev.Data, &d) != nil {
		return
	}
	it := &item{kind: kindTool, timeMS: ts, status: "completed", toolOut: d.output()}
	if start := pending[d.ToolCallID]; start != nil {
		it.toolName, it.toolIn = start.ToolName, start.Arguments
		delete(pending, d.ToolCallID)
	}
	if d.Success != nil && !*d.Success {
		it.status = "error"
	}
	st := s.stream(ev.AgentID)
	st.touch(ts)
	st.items = append(st.items, it)
}

// output is the tool's result, or else its error message (or the whole error
// when it has no message).
func (d *rawToolComplete) output() any {
	if d.Result != nil && d.Result.Content != nil {
		return d.Result.Content
	}
	if d.Error == nil {
		return nil
	}
	if m, ok := d.Error.(map[string]any); ok && m["message"] != nil {
		return m["message"]
	}
	return d.Error
}

// subagentByID returns the subagent with the given id, adding it when new.
func (s *session) subagentByID(id string) (sa *subagent, added bool) {
	if sa = s.subagents[id]; sa != nil {
		return sa, false
	}
	sa = &subagent{id: id}
	s.subagents[id] = sa
	s.order = append(s.order, id)
	return sa, true
}

func (s *session) onSubagentStarted(ev *rawEvent, ts int64) {
	var d rawSubagent
	if json.Unmarshal(ev.Data, &d) != nil || d.ToolCallID == "" {
		return
	}
	sa, _ := s.subagentByID(d.ToolCallID)
	sa.name, sa.displayName, sa.model, sa.startMS = d.AgentName, d.AgentDisplayName, d.Model, ts
	s.stream(d.ToolCallID).touch(ts)
}

func (s *session) onSubagentCompleted(ev *rawEvent, ts int64) {
	var d rawSubagent
	if json.Unmarshal(ev.Data, &d) != nil || d.ToolCallID == "" {
		return
	}
	sa, added := s.subagentByID(d.ToolCallID)
	if added {
		sa.name, sa.displayName, sa.model = d.AgentName, d.AgentDisplayName, d.Model
	}
	sa.completed, sa.endMS, sa.durationMS = true, ts, d.DurationMS
	s.stream(d.ToolCallID).touch(ts)
}

func (s *session) onShutdown(ev *rawEvent) {
	var d rawShutdown
	if json.Unmarshal(ev.Data, &d) != nil {
		return
	}
	var u shutdownUsage
	for _, m := range d.ModelMetrics {
		// Fresh input comes only from tokenDetails.input: usage.inputTokens
		// includes cache read/write and is never used.
		if m.TokenDetails.Input != nil {
			u.in += m.TokenDetails.Input.TokenCount
		}
		u.out += m.Usage.OutputTokens
		u.cr += m.Usage.CacheReadTokens
		u.cw += m.Usage.CacheWriteTokens
		u.reason += m.Usage.ReasoningTokens
	}
	s.shutdowns = append(s.shutdowns, u)
}

// resolveParents sets each subagent's parent from the agentId of the
// assistant message that requested its task call. subagent.started itself
// carries the subagent's own id, so it cannot be used for nesting.
func (s *session) resolveParents() {
	for _, sa := range s.subagents {
		sa.parent = ""
		if t := s.tasks[sa.id]; t != nil && t.owner != sa.id {
			if _, ok := s.subagents[t.owner]; ok {
				sa.parent = t.owner
			}
		}
	}
	// Break any cycle by re-rooting its members.
	for _, sa := range s.subagents {
		seen := map[string]bool{sa.id: true}
		for p := sa.parent; p != ""; p = s.subagents[p].parent {
			if seen[p] {
				sa.parent = ""
				break
			}
			seen[p] = true
		}
	}
}

// --- discovery and caching ---

type cachedSession struct {
	info    os.FileInfo
	offset  int64
	mark    []byte // provider.ReadMark at offset
	wsTime  int64
	parsed  *session
	pending map[string]*rawToolStart
}

// scan parses every <root>/session-state/<id>/events.jsonl, reusing cached
// parses and parsing only the newly appended tail. Called with p.mu held.
func (p *Provider) scan() []*session {
	entries, err := os.ReadDir(p.stateDir())
	if err != nil {
		return nil
	}
	var out []*session
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if s := p.loadSession(e.Name()); s != nil {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// loadSession parses a session's events.jsonl, caching by file identity and
// parsing only the newly appended tail; a truncated or rewritten file is
// re-parsed from the start. An unterminated trailing line stays at offset
// until its newline arrives. workspace.yaml is re-read when its mtime changes.
// Called with p.mu held.
func (p *Provider) loadSession(id string) *session {
	dir := filepath.Join(p.stateDir(), id)
	path := filepath.Join(dir, "events.jsonl")
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil
	}
	wsPath := filepath.Join(dir, "workspace.yaml")
	var wsTime int64
	if wi, err := os.Stat(wsPath); err == nil {
		wsTime = wi.ModTime().UnixNano()
	}
	if p.cache == nil {
		p.cache = map[string]cachedSession{}
	}
	c := p.cache[path]
	if provider.FileReplaced(path, c.info, info, c.offset, c.mark) {
		c = cachedSession{parsed: newSession(id, dir), pending: map[string]*rawToolStart{}}
	}
	s := c.parsed
	if c.info == nil || c.wsTime != wsTime {
		s.ws, _ = readWorkspace(wsPath)
		c.wsTime = wsTime
	}
	if !provider.FileUnchanged(c.info, info) {
		c.offset = provider.TailFile(path, c.offset, func(b []byte) {
			if len(bytes.TrimSpace(b)) > 0 {
				s.apply(b, c.pending)
			}
		})
		c.mark = provider.ReadMark(path, c.offset)
		c.info = info
		s.resolveParents()
	}
	p.cache[path] = c
	return s
}

// lookupNode resolves a node id ("<sid>" or "<sid>/<agentId>").
func (p *Provider) lookupNode(nodeID string) (*session, string, bool) {
	sid, agentID, _ := strings.Cut(nodeID, "/")
	if sid == "" || sid == "." || sid == ".." || strings.ContainsAny(sid, `\`) {
		return nil, "", false
	}
	s := p.loadSession(sid)
	if s == nil {
		return nil, "", false
	}
	if agentID != "" {
		if _, ok := s.subagents[agentID]; !ok {
			return nil, "", false
		}
	}
	return s, agentID, true
}
