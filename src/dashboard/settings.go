package dashboard

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// The page's own settings (filters, time span, alerts, data source paths,
// language…) live in the browser's localStorage, which is per origin: the
// dashboard started on another port (8788 when 8787 is taken) would get a
// separate set. So the page mirrors them into one file in the user's config
// dir, and the server inlines that file into the page it serves, making the
// settings the same whatever port the dashboard runs on.

const (
	settingsMaxKey   = 200
	settingsMaxTotal = 4 << 20 // bytes of keys and values together
)

type settingsStore struct {
	mu   sync.Mutex
	path string // "" = no storage (the page keeps only its localStorage)
}

// defaultSettingsPath is <user config dir>/ai-sessions-dashboard/settings.json.
func defaultSettingsPath() string {
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "ai-sessions-dashboard", "settings.json")
}

// load returns the stored items and whether a file exists.
func (ss *settingsStore) load() (map[string]string, bool) {
	items := map[string]string{}
	if ss.path == "" {
		return items, false
	}
	b, err := os.ReadFile(ss.path)
	if err != nil {
		return items, false
	}
	var saved struct {
		Items map[string]string `json:"items"`
	}
	if json.Unmarshal(b, &saved) != nil {
		return items, false
	}
	for k, v := range saved.Items {
		if validSettingKey(k) {
			items[k] = v
		}
	}
	return items, true
}

func (ss *settingsStore) save(items map[string]string) error {
	if ss.path == "" {
		return errors.New("no config dir to store settings in")
	}
	b, err := json.MarshalIndent(map[string]any{"items": items}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(ss.path), 0o755); err != nil {
		return err
	}
	tmp := ss.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, ss.path)
}

func validSettingKey(k string) bool {
	return k != "" && len(k) <= settingsMaxKey && !strings.ContainsAny(k, "\x00\n\r")
}

// pageJSON is the stored settings as {"saved":…,"items":…} for the page's
// inline <script type="application/json">; json.Marshal escapes < and >, so
// a value can't close the script element.
func (ss *settingsStore) pageJSON() string {
	ss.mu.Lock()
	items, saved := ss.load()
	ss.mu.Unlock()
	b, err := json.Marshal(map[string]any{"saved": saved, "items": items})
	if err != nil {
		return `{"saved":false,"items":{}}`
	}
	return string(b)
}

func (s *server) getSettings(w http.ResponseWriter) {
	s.settings.mu.Lock()
	defer s.settings.mu.Unlock()
	items, saved := s.settings.load()
	writeJSON(w, http.StatusOK, map[string]any{"saved": saved, "items": items})
}

// postSettings changes the stored settings. Body:
//
//	{"items": {"key": "value", "other": null}}  — merged; null deletes
//	{"replace": true, "items": {…}}             — replaces them all
func (s *server) postSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Items   map[string]*string `json:"items"`
		Replace bool               `json:"replace"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*settingsMaxTotal)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON body: " + err.Error()})
		return
	}
	s.settings.mu.Lock()
	defer s.settings.mu.Unlock()
	items, _ := s.settings.load()
	if body.Replace {
		items = map[string]string{}
	}
	for k, v := range body.Items {
		if !validSettingKey(k) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad settings key"})
			return
		}
		if v == nil {
			delete(items, k)
		} else {
			items[k] = *v
		}
	}
	total := 0
	for k, v := range items {
		total += len(k) + len(v)
	}
	if total > settingsMaxTotal {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "error": "settings too large"})
		return
	}
	if err := s.settings.save(items); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "saved": true, "items": items})
}
