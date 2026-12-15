package dashboard

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/artur-faizov/token-monitor/src/provider"
)

type taskTag struct {
	task, title, role string
}

func sessionTasksPath(settings string) string {
	return sessionMetadataPath(settings, "AI_SESSIONS_TASKS_FILE", "session-tasks.json")
}

func validTaskText(s string, limit int) bool {
	return s != "" && strings.TrimSpace(s) == s && utf8.RuneCountInString(s) <= limit &&
		strings.IndexFunc(s, unicode.IsControl) == -1
}

func readSessionTasks(path string) map[string]taskTag {
	var file struct {
		Version int               `json:"version"`
		Tasks   []json.RawMessage `json:"tasks"`
	}
	if !readSessionMetadata(path, &file) || file.Version != 1 {
		return nil
	}
	tags := make(map[string]taskTag)
records:
	for _, raw := range file.Tasks {
		var row map[string]string
		if json.Unmarshal(raw, &row) != nil {
			continue
		}
		for key := range row {
			switch key {
			case "session", "task", "title", "role":
			default:
				continue records
			}
		}
		id := row["session"]
		if !qualifiedSessionID(id, "codex") && !qualifiedSessionID(id, "claude") {
			continue
		}
		title, hasTitle := row["title"]
		role, hasRole := row["role"]
		if !validTaskText(row["task"], 200) || hasTitle && !validTaskText(title, 200) || hasRole && !validTaskText(role, 80) {
			continue
		}
		tag := taskTag{row["task"], title, role}
		if old, ok := tags[id]; ok && old != tag {
			tag = taskTag{} // conflicting records stay ambiguous in either order
		}
		tags[id] = tag
	}
	return tags
}

// Tag the final tree in place without changing parentage or accounting. An
// untagged root represents its descendants only when they agree on one task.
// Roles belong to individual sessions and never propagate.
func applySessionTasks(roots []*provider.SessionNode, tags map[string]taskTag) {
	if len(tags) == 0 {
		return
	}
	for _, root := range roots {
		var task, title string
		var mixedTasks, mixedTitles bool
		var visit func(*provider.SessionNode)
		visit = func(n *provider.SessionNode) {
			if tag := tags[n.ID]; tag.task != "" {
				n.Task, n.TaskTitle, n.Role = tag.task, tag.title, tag.role
				if task != "" && task != tag.task {
					mixedTasks = true
				}
				task = tag.task
				if tag.title != "" {
					if title != "" && title != tag.title {
						mixedTitles = true
					}
					title = tag.title
				}
			}
			for _, child := range n.Children {
				visit(child)
			}
		}
		visit(root)
		if _, assigned := tags[root.ID]; !assigned && !mixedTasks {
			root.Task = task
			if !mixedTitles {
				root.TaskTitle = title
			}
		}
	}
}
