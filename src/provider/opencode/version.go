package opencode

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// Capture runs are supported for opencode 1.x and later: both write the
// SQLite DB the dashboard reads and take OPENCODE_DB and
// OPENCODE_CONFIG_CONTENT; only the run flags differ (see captureRunFlags).
// Older versions keep the inferred split.
const minCaptureMajor = 1

var (
	// installedVersion is the version of the opencode in PATH ("" when it is
	// missing or does not answer); tests swap in a fixed one.
	installedVersion = cachedExeVersion

	verMu   sync.Mutex
	verVal  string
	verTime time.Time
)

// verTTL bounds how long a looked-up version is reused: asking the exe costs
// a process start, and an upgrade is seen within this time.
const verTTL = 10 * time.Minute

func cachedExeVersion() string {
	verMu.Lock()
	defer verMu.Unlock()
	if !verTime.IsZero() && time.Since(verTime) < verTTL {
		return verVal
	}
	verVal = ""
	if exe, err := lookExe(); err == nil {
		verVal = exeVersion(exe)
	}
	verTime = time.Now()
	return verVal
}

// captureSupported tells whether version v ("2.5.1", "v2.5.1") can run a capture.
func captureSupported(v string) bool {
	return versionMajor(v) >= minCaptureMajor
}

// versionMajor is the major number of v ("2.5.1", "v2.5.1"); 0 when unknown.
func versionMajor(v string) int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	major, _, _ := strings.Cut(v, ".")
	n, err := strconv.Atoi(major)
	if err != nil {
		return 0
	}
	return n
}

// captureRunFlags are the extra flags of `opencode run` for version v: 2.x
// knows --standalone (never attach to a running server) and --archived (the
// session stays out of the list); 1.x has neither, but its run already starts
// its own server and OPENCODE_DB keeps the session out of the user's DB.
func captureRunFlags(v string) []string {
	if versionMajor(v) >= 2 {
		return []string{"--standalone", "--archived"}
	}
	return nil
}
