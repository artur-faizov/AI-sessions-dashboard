package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// claudeUsageLine holds the fields of a transcript line that tell a hook
// ran or a slash command expanded a skill.
type claudeUsageLine struct {
	Type       string          `json:"type"`
	Subtype    string          `json:"subtype"`
	Timestamp  string          `json:"timestamp"`
	IsMeta     bool            `json:"isMeta"`
	ForkedFrom json.RawMessage `json:"forkedFrom"`
	Message    *claudeRawMsg   `json:"message"`
	// attachment lines: hook_success, hook_additional_context,
	// hook_blocking_error, hook_non_blocking_error, async_hook_response, …
	Attachment *claudeHookAttach `json:"attachment"`
	// progress lines: data.type hook_progress
	Data *claudeHookAttach `json:"data"`
	// system stop_hook_summary lines
	HookInfos []struct {
		Command string `json:"command"`
	} `json:"hookInfos"`
	HookErrors            []any `json:"hookErrors"`
	PreventedContinuation bool  `json:"preventedContinuation"`
}

type claudeHookAttach struct {
	Type          string `json:"type"`
	HookName      string `json:"hookName"`
	HookEvent     string `json:"hookEvent"`
	ToolUseID     string `json:"toolUseID"`
	Command       string `json:"command"`
	Content       any    `json:"content"`
	Stdout        string `json:"stdout"`
	Stderr        string `json:"stderr"`
	BlockingError *struct {
		BlockingError string `json:"blockingError"`
		Command       string `json:"command"`
	} `json:"blockingError"`
}

const claudeSkillBase = "Base directory for this skill:"

// SessionUsage lists the hooks the transcript recorded and the skills typed
// as slash commands (a command line followed by the skill's expansion).
// Skill tool calls, SKILL.md reads and subagents come from the segments.
func (c *Provider) SessionUsage(sid string) ([]provider.Usage, error) {
	c.mu.Lock()
	f := c.findSessionFile(sid)
	c.mu.Unlock()
	if f == nil {
		return nil, fmt.Errorf("session not found: %s", sid)
	}
	data, err := os.ReadFile(f.path)
	if err != nil {
		return nil, err
	}
	us := claudeUsageOf(data)
	for i := range us {
		if us[i].Kind == provider.UsageSkillDir {
			us[i].Local = provider.LocalPath(us[i].Detail, c.DataPath())
		}
	}
	return us, nil
}

func claudeUsageOf(data []byte) []provider.Usage {
	var out []provider.Usage
	seenHook := map[string]bool{} // hookName|toolUseID of recorded attachments
	var progress []provider.Usage
	var progKeys []string
	var pendCmd *provider.Usage // last slash command, waiting for a skill expansion
	var skillQ []string         // skills the Skill tool launched, waiting for their expansion
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.Contains(line, "hook") && !strings.Contains(line, "command-name") && !strings.Contains(line, claudeSkillBase) && !strings.Contains(line, `"name":"Skill"`) {
			if strings.Contains(line, `"type":"user"`) || strings.Contains(line, `"type":"assistant"`) {
				pendCmd = nil
			}
			continue
		}
		var l claudeUsageLine
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &l) != nil || len(l.ForkedFrom) > 0 {
			continue
		}
		t := claudeParseMS(l.Timestamp)
		switch {
		case l.Type == "attachment" && l.Attachment != nil && claudeIsHook(l.Attachment.Type):
			a := l.Attachment
			u := claudeHookUsage(a, t)
			seenHook[a.HookName+"|"+a.ToolUseID] = true
			out = append(out, u)
		case l.Type == "progress" && l.Data != nil && l.Data.Type == "hook_progress":
			progress = append(progress, claudeHookUsage(l.Data, t))
			progKeys = append(progKeys, l.Data.HookName+"|"+l.Data.ToolUseID)
		case l.Type == "system" && l.Subtype == "stop_hook_summary":
			for _, h := range l.HookInfos {
				out = append(out, provider.Usage{Kind: provider.UsageHook, Name: claudeHookLabel("Stop", h.Command),
					Via: "Stop", Time: t, Detail: h.Command, Err: len(l.HookErrors) > 0 || l.PreventedContinuation})
			}
		case l.Type == "assistant" && l.Message != nil:
			var blocks []claudeRawBlock
			if json.Unmarshal(l.Message.Content, &blocks) == nil {
				for _, b := range blocks {
					if in, ok := b.Input.(map[string]any); ok && b.Type == "tool_use" && b.Name == "Skill" {
						s, _ := in["skill"].(string)
						skillQ = append(skillQ, strings.TrimPrefix(s, "/"))
					}
				}
			}
			pendCmd = nil
		case l.Type == "user" && l.Message != nil:
			text := claudeLineText(l.Message.Content)
			if l.IsMeta && strings.HasPrefix(strings.TrimSpace(text), claudeSkillBase) {
				dir := strings.TrimSpace(strings.SplitN(strings.TrimPrefix(strings.TrimSpace(text), claudeSkillBase), "\n", 2)[0])
				name := ""
				switch {
				case pendCmd != nil:
					name = pendCmd.Name
					out = append(out, *pendCmd)
				case len(skillQ) > 0:
					name, skillQ = skillQ[0], skillQ[1:]
				}
				pendCmd = nil
				if dir != "" {
					out = append(out, provider.Usage{Kind: provider.UsageSkillDir, Name: firstOf(name, path.Base(strings.ReplaceAll(dir, `\`, "/"))), Detail: dir, Time: t})
				}
				continue
			}
			pendCmd = nil
			if !l.IsMeta {
				if cmd, _ := claudeCommand(text); cmd != "" {
					name, args, _ := strings.Cut(strings.TrimPrefix(cmd, "/"), " ")
					pendCmd = &provider.Usage{Kind: provider.UsageSkill, Name: name, Via: "slash", Time: t, Detail: args}
				}
			}
		}
	}
	for i, u := range progress {
		if !seenHook[progKeys[i]] {
			out = append(out, u)
		}
	}
	return out
}

func claudeIsHook(typ string) bool {
	return strings.HasPrefix(typ, "hook_") || typ == "async_hook_response"
}

func claudeHookUsage(a *claudeHookAttach, t int64) provider.Usage {
	cmd := a.Command
	detail := ""
	if b := a.BlockingError; b != nil {
		cmd = firstOf(cmd, b.Command)
		detail = b.BlockingError
	}
	if detail == "" {
		if s, ok := a.Content.(string); ok {
			detail = s
		}
	}
	detail = firstOf(detail, a.Stderr, a.Stdout)
	if cmd != "" {
		detail = strings.TrimSpace(cmd + "\n" + detail)
	}
	ev := a.HookEvent
	if ev == "" {
		ev, _, _ = strings.Cut(a.HookName, ":")
	}
	name := firstOf(a.HookName, claudeHookLabel(ev, cmd))
	return provider.Usage{Kind: provider.UsageHook, Name: name, Via: ev, Time: t, Detail: detail,
		Err: strings.Contains(a.Type, "error") || strings.Contains(a.Type, "stopped") || strings.Contains(a.Type, "cancel")}
}

// claudeHookLabel names a hook known only by its event and command.
func claudeHookLabel(ev, cmd string) string {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return ev
	}
	return ev + ": " + filepath.Base(filepath.ToSlash(strings.Trim(f[0], `"'`)))
}

func firstOf(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

// claudeLineText joins a message's text: a plain string or text blocks.
func claudeLineText(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var blocks []claudeRawBlock
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// UsageBatch reads the segments and usage of sids over one scan of the
// projects dir; the transcripts are read after the lock is released.
func (c *Provider) UsageBatch(sids []string) map[string]provider.UsageData {
	out := map[string]provider.UsageData{}
	paths := map[string]string{}
	c.mu.Lock()
	idx, live := c.scanIndex(), c.liveStatuses()
	for _, sid := range sids {
		s := idx.lookup(sid)
		if s == nil {
			continue
		}
		segs, err := c.segmentsIn(idx, live, sid)
		if err != nil {
			continue
		}
		out[sid] = provider.UsageData{Segs: segs}
		paths[sid] = s.file.path
	}
	c.mu.Unlock()
	root := c.DataPath()
	for sid, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		us := claudeUsageOf(data)
		for i := range us {
			if us[i].Kind == provider.UsageSkillDir {
				us[i].Local = provider.LocalPath(us[i].Detail, root)
			}
		}
		d := out[sid]
		d.Extra = us
		out[sid] = d
	}
	return out
}
