package dashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

func sessionMetadataPath(settings, env, filename string) string {
	if path, set := os.LookupEnv(env); set {
		if filepath.IsAbs(path) {
			return path
		}
		return ""
	}
	if settings == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(settings), filename)
}

const maxMetadataBytes = 4 << 20

var sessionUUID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func qualifiedSessionID(id, prov string) bool {
	raw, ok := strings.CutPrefix(id, prov+idSep)
	return ok && sessionUUID.MatchString(raw)
}

// Only read local regular files. A missing or invalid file leaves the native
// dashboard data available even if a writer is interrupted.
func readSessionMetadata(path string, dst any) bool {
	if path == "" {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxMetadataBytes {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && len(data) <= maxMetadataBytes && utf8.Valid(data) && json.Unmarshal(data, dst) == nil
}
