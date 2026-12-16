package dashboard

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
	"github.com/artur-faizov/token-monitor/src/provider/folder"
)

type exportErr struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

// postExport writes one file per requested top-level session (subagents
// included) into dir. Existing files are never overwritten: they are reported
// as skipped. Content-Type must be application/json, which a cross-site form
// cannot send without a CORS preflight.
func (s *server) postExport(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"ok": false, "error": "content type must be application/json"})
		return
	}
	var body struct {
		IDs   []string          `json:"ids"`
		Dir   string            `json:"dir"`
		Names map[string]string `json:"names"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON body"})
		return
	}
	dir := provider.ExpandUser(strings.TrimSpace(body.Dir))
	if dir == "" || !filepath.IsAbs(dir) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "dir must be an absolute path"})
		return
	}
	if len(body.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "no sessions selected"})
		return
	}
	written, skipped, failed := []string{}, []string{}, []exportErr{}
	s.collectRoots(body.IDs, body.Names, func(id string, f *folder.File, err error) {
		if err == nil {
			_, err = folder.Write(dir, f)
		}
		switch {
		case errors.Is(err, folder.ErrExists):
			skipped = append(skipped, id)
		case err != nil:
			failed = append(failed, exportErr{id, err.Error()})
		default:
			written = append(written, id)
		}
	})
	if fp, ok := findProvider(s.providers, folder.SourceName).(interface{ Remember(string) }); ok {
		fp.Remember(dir)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": len(failed) == 0, "dir": dir, "written": written, "skipped": skipped, "errors": failed})
}

// collectRoots builds the export file of every top-level session in ids and
// hands it to fn, or the error that kept it from being built. Each provider's
// tree is built once, on the first id that names it.
func (s *server) collectRoots(ids []string, names map[string]string, fn func(id string, f *folder.File, err error)) {
	now := time.Now().UnixMilli()
	roots := map[provider.Provider]map[string]*provider.SessionNode{}
	treeErr := map[provider.Provider]error{}
	for _, id := range ids {
		p, raw := s.route(id)
		if p == nil {
			fn(id, nil, errors.New("unknown provider in id"))
			continue
		}
		byID, seen := roots[p]
		if !seen {
			byID = map[string]*provider.SessionNode{}
			roots[p] = byID
			if err := p.Available(); err != nil {
				treeErr[p] = err
			} else if nodes, err := p.BuildTree(now); err != nil {
				treeErr[p] = err
			} else {
				for _, n := range nodes {
					byID[n.ID] = n
				}
			}
		}
		if err := treeErr[p]; err != nil {
			fn(id, nil, err)
			continue
		}
		root := byID[raw]
		if root == nil {
			fn(id, nil, errors.New("not a top-level session"))
			continue
		}
		f, err := folder.Collect(p, root, ownNames(p.Name(), names), now)
		fn(id, f, err)
	}
}

// countWriter counts the bytes written to it.
type countWriter struct{ n int64 }

func (c *countWriter) Write(b []byte) (int, error) { c.n += int64(len(b)); return len(b), nil }

// postExportSize tells how many bytes the export file of each requested
// top-level session would take: the file is built exactly as for an export
// and encoded into a counter, nothing is written. Body: {"ids", "names"}.
func (s *server) postExportSize(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"ok": false, "error": "content type must be application/json"})
		return
	}
	var body struct {
		IDs   []string          `json:"ids"`
		Names map[string]string `json:"names"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON body"})
		return
	}
	sizes, failed := map[string]int64{}, []exportErr{}
	var total int64
	s.collectRoots(body.IDs, body.Names, func(id string, f *folder.File, err error) {
		if err == nil {
			c := &countWriter{}
			if err = folder.Encode(c, f); err == nil {
				sizes[id] = c.n
				total += c.n
			}
		}
		if err != nil {
			failed = append(failed, exportErr{id, err.Error()})
		}
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": len(failed) == 0, "sizes": sizes, "total": total, "errors": failed})
}

// ownNames keeps the local renames of prov's sessions, keyed by their own ids
// (export files are provider-neutral and never carry the qualified prefix).
func ownNames(prov string, names map[string]string) map[string]string {
	out := map[string]string{}
	for id, nm := range names {
		if raw, ok := strings.CutPrefix(id, prov+idSep); ok {
			out[raw] = nm
		}
	}
	return out
}

// getBrowse lists the sub-directories of ?path= (home when empty) for the
// folder picker. Hidden directories are left out.
func (s *server) getBrowse(w http.ResponseWriter, r *http.Request) {
	path := provider.ExpandUser(strings.TrimSpace(r.URL.Query().Get("path")))
	if path == "" {
		path, _ = os.UserHomeDir()
	}
	path = filepath.Clean(path)
	entries, err := os.ReadDir(path)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "path": path})
		return
	}
	dirs := []string{}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Strings(dirs)
	parent := filepath.Dir(path)
	if parent == path {
		parent = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "parent": parent, "dirs": dirs})
}
