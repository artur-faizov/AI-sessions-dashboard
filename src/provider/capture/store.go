package capture

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// Capture is one stored capture: the parsed prefix of a fresh session of
// Tool in Dir. The latest one per tool and folder is kept.
type Capture struct {
	Time     int64                  `json:"time"` // unix ms
	Tool     string                 `json:"tool"`
	Version  string                 `json:"version,omitempty"`
	Provider string                 `json:"provider,omitempty"`
	Model    string                 `json:"model,omitempty"`
	Dir      string                 `json:"dir"`
	Format   string                 `json:"format"`
	Items    []provider.ContextItem `json:"items"`
}

// Info is the capture's summary for a /api/context payload.
func (c *Capture) Info() *provider.CaptureInfo {
	model := c.Model
	if c.Provider != "" && model != "" {
		model = c.Provider + "/" + model
	}
	return &provider.CaptureInfo{Time: c.Time, Tool: c.Tool, Version: c.Version, Model: model, Dir: c.Dir}
}

// Root is the captures folder: <user config dir>/ai-sessions-dashboard/
// captures, next to the dashboard's settings.json. Tests point it elsewhere.
var Root = defaultRoot()

func defaultRoot() string {
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "ai-sessions-dashboard", "captures")
}

// file is <Root>/<tool>/<sha1 of the clean folder path>.json. Windows paths
// are case-insensitive, so they are hashed lower-cased.
func file(tool, dir string) string {
	key := filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	sum := sha1.Sum([]byte(key))
	return filepath.Join(Root, tool, hex.EncodeToString(sum[:])+".json")
}

// Save stores c as the latest capture of its tool and folder.
func Save(c *Capture) error {
	if Root == "" {
		return errors.New("no config dir to store captures in")
	}
	path := file(c.Tool, c.Dir)
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load returns the latest capture of tool in dir, or nil, nil when there is none.
func Load(tool, dir string) (*Capture, error) {
	if Root == "" || dir == "" {
		return nil, nil
	}
	b, err := os.ReadFile(file(tool, dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c Capture
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	return &c, nil
}
