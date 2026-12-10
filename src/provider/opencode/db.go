package opencode

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/artur-faizov/token-monitor/src/provider"

	_ "modernc.org/sqlite"
)

var errDBNotOpen = errors.New("db_not_found")

// validateDB reports whether path exists, opens read-only, and has a session
// table: session (opencode 1.x) or session_v2 (opencode 2.x).
func validateDB(path string) (bool, string) {
	if path == "" {
		return false, "empty path"
	}
	if _, err := os.Stat(path); err != nil {
		return false, fmt.Sprintf("file not found: %s", path)
	}
	pool, err := sql.Open("sqlite", provider.RODSN(path))
	if err != nil {
		return false, err.Error()
	}
	defer pool.Close()
	if err := pool.Ping(); err != nil {
		return false, err.Error()
	}
	v1, v2, err := tableNames(pool)
	if err != nil {
		return false, err.Error()
	}
	if !v1 && !v2 {
		return false, "no session table"
	}
	return true, ""
}

// ParseDBFlag extracts the --db PATH / --db=PATH CLI override ("" when absent).
func ParseDBFlag(argv []string) string {
	v, _ := provider.FlagValue(argv, "--db")
	return v
}

// dbCandidates returns candidate DB paths in priority order (cli, env, platform defaults), deduplicated.
func dbCandidates(cliPath, envPath string) []string {
	var out []string
	if cliPath != "" {
		out = append(out, provider.ExpandUser(cliPath))
	}
	if envPath != "" {
		out = append(out, provider.ExpandUser(envPath))
	}
	home, _ := os.UserHomeDir()
	xdg := os.Getenv("XDG_DATA_HOME")
	if xdg == "" {
		xdg = filepath.Join(home, ".local", "share")
	}
	out = append(out, filepath.Join(xdg, "opencode", "opencode.db"))
	switch runtime.GOOS {
	case "darwin":
		out = append(out, filepath.Join(home, "Library", "Application Support", "opencode", "opencode.db"))
	case "windows":
		for _, v := range []string{"APPDATA", "LOCALAPPDATA"} {
			if base := os.Getenv(v); base != "" {
				out = append(out, filepath.Join(base, "opencode", "opencode.db"))
			}
		}
	}
	seen := map[string]bool{}
	var uniq []string
	for _, p := range out {
		if !seen[p] {
			seen[p] = true
			uniq = append(uniq, p)
		}
	}
	return uniq
}

// resolveDB picks the first valid candidate; else reports the first candidate with found=false.
func resolveDB(cliPath string) (string, bool) {
	cands := dbCandidates(cliPath, os.Getenv("DB_PATH"))
	for _, p := range cands {
		if ok, _ := validateDB(p); ok {
			return p, true
		}
	}
	if len(cands) == 0 {
		return "", false
	}
	return cands[0], false
}
