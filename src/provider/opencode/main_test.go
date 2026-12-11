package opencode

import (
	"os"
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
	"github.com/artur-faizov/token-monitor/src/provider/capture"
)

func TestMain(m *testing.M) {
	// the test binary is also the fake opencode of the capture tests
	if os.Getenv(fakeOpencodeEnv) != "" {
		os.Exit(fakeOpencode())
	}
	provider.ProcDirs = func(string) map[string]int { return nil } // heuristic only
	provider.ProcChildren = func(string) map[string][]int64 { return nil }
	// captures never go to the user's config dir
	root, err := os.MkdirTemp("", "opencode-test-captures-")
	if err != nil {
		panic(err)
	}
	capture.Root = root
	installedVersion = func() string { return "2.5.1" }
	code := m.Run()
	os.RemoveAll(root)
	os.Exit(code)
}
