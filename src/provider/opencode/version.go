package opencode

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// Capture runs are supported for opencode 1.3.0 and later: 1.3.0 is the
// first 1.x that honors OPENCODE_DB (1.2.9 opens the user's regular DB even
// with the override, so a run there would write into the user's history);
// 2.x is verified too. Both write the SQLite DB the dashboard reads and take
// OPENCODE_CONFIG_CONTENT; only the run flags differ (see captureRunFlags).
// Older versions keep the inferred split.
const (
	minCaptureMajor = 1
	minCaptureMinor = 3
)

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
	major, minor := versionNums(v)
	return major > minCaptureMajor || major == minCaptureMajor && minor >= minCaptureMinor
}

// versionNums is the major and minor number of v ("2.5.1", "v2.5.1");
// 0, 0 when unknown.
func versionNums(v string) (int, int) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	major, rest, _ := strings.Cut(v, ".")
	maj, err := strconv.Atoi(major)
	if err != nil {
		return 0, 0
	}
	minor, _, _ := strings.Cut(rest, ".")
	min, _ := strconv.Atoi(minor)
	return maj, min
}

// captureRunFlags are the extra flags of `opencode run` for version v: 2.x
// knows --standalone (never attach to a running server) and --archived (the
// session stays out of the list); 1.x has neither, but its run already starts
// its own server and OPENCODE_DB keeps the session out of the user's DB.
func captureRunFlags(v string) []string {
	if major, _ := versionNums(v); major >= 2 {
		return []string{"--standalone", "--archived"}
	}
	return nil
}
