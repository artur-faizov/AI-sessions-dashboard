package opencode

import (
	"github.com/artur-faizov/token-monitor/src/provider"
)

// opencode keeps a pending permission prompt in memory only, so a tool that
// waits for one is told from a running tool by timing:
//   - bash: no child process started since the tool did (after shellGraceMS)
//   - a fast tool (edit, read, ...): still running after fastToolMS
const (
	shellGraceMS = 1500
	fastToolMS   = 3000
)

var fastTools = map[string]bool{
	"edit": true, "write": true, "patch": true, "multiedit": true, "apply_patch": true,
	"read": true, "glob": true, "grep": true, "list": true, "todowrite": true, "todoread": true,
}

// lastLiveMsg returns the newest message that counts for the live state: a
// user message, an assistant one or v2's idle one; v2 bookkeeping messages
// (model switches, ...) do not count.
func lastLiveMsg(msgs []msg) *msg {
	for i := len(msgs) - 1; i >= 0; i-- {
		if r := msgs[i].role(); msgs[i].d == nil || r == "user" || r == "assistant" || r == "idle" {
			return &msgs[i]
		}
	}
	return nil
}

// deriveState derives the live state from the newest message's data and, for
// an unfinished assistant turn, its parts. children are the start times of
// the opencode process children in the session's dir (nil when unknown).
func deriveState(d map[string]any, pds []map[string]any, nowMS int64, children []int64) string {
	if d == nil {
		return ""
	}
	switch d["role"] {
	case "idle":
		return provider.StateIdle
	case "assistant":
	default:
		return provider.StateBusy
	}
	if num(sub(d, "time")["completed"]) > 0 {
		if d["finish"] == "tool-calls" && d["error"] == nil {
			return provider.StateBusy
		}
		return provider.StateIdle
	}
	state := provider.StateBusy
	for _, pd := range pds {
		if pd == nil || pd["type"] != "tool" {
			continue
		}
		st := sub(pd, "state")
		if st["status"] != "running" && st["status"] != "pending" {
			continue
		}
		tool, _ := pd["tool"].(string)
		if provider.IsAskTool(tool) {
			return provider.StateAsk
		}
		if toolAwaitsPermission(tool, num(sub(st, "time")["start"]), nowMS, children) {
			state = provider.StatePerm
		}
	}
	return state
}

// toolAwaitsPermission guesses whether a running tool started at startMS is
// blocked on a permission prompt rather than doing its work.
func toolAwaitsPermission(tool string, startMS, nowMS int64, children []int64) bool {
	if startMS <= 0 {
		return false
	}
	ran := nowMS - startMS
	switch {
	case tool == "bash" || tool == "shell": // v1 bash, v2 shell
		if children == nil || ran < shellGraceMS {
			return false
		}
		for _, c := range children {
			if c >= startMS-1000 { // clock ticks vs ms: allow a little skew
				return false
			}
		}
		return true
	case fastTools[tool]:
		return ran > fastToolMS
	}
	return false
}
