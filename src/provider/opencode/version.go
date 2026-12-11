package opencode

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// Capture runs are supported for opencode 2.x and later only: the run relies
// on its 2.x CLI (--standalone, --archived, OPENCODE_DB) and was checked
// against its request format. Older versions keep the inferred split.
const minCaptureMajor = 2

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
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	major, _, _ := strings.Cut(v, ".")
	n, err := strconv.Atoi(major)
	return err == nil && n >= minCaptureMajor
}
