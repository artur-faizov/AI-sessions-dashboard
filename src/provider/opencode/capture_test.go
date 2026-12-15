package opencode

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
	"github.com/artur-faizov/token-monitor/src/provider/capture"
)

// fakeOpencodeEnv makes the test binary act as opencode: the value says how.
const fakeOpencodeEnv = "FAKE_OPENCODE_MODE"

// fakeOpencodeArgsEnv overrides the run args the fake expects (1.x runs
// without --standalone --archived).
const fakeOpencodeArgsEnv = "FAKE_OPENCODE_ARGS"

// fakeOpencodeVersionEnv is the version the fake reports for --version (the
// fresh check RunCapture does); empty means 2.5.1.
const fakeOpencodeVersionEnv = "FAKE_OPENCODE_VERSION"

// fakeOpencode checks what a capture run gives opencode and posts to the
// baseURL from OPENCODE_CONFIG_CONTENT like opencode 2.5 does: a title
// request without tools, then the first call. Then it hangs, to be killed.
func fakeOpencode() int {
	fail := func(f string, a ...any) int { fmt.Fprintf(os.Stderr, "fake opencode: "+f+"\n", a...); return 3 }
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		ver := os.Getenv(fakeOpencodeVersionEnv)
		if ver == "" {
			ver = "2.5.1"
		}
		fmt.Println(ver)
		return 0
	}
	args := strings.Join(os.Args[1:], " ")
	want := os.Getenv(fakeOpencodeArgsEnv)
	if want == "" {
		want = "run --standalone --archived -m gis/m1 hi"
	}
	if args != want {
		return fail("args %q, want %q", args, want)
	}
	if os.Getenv("OPENCODE_DISABLE_AUTOUPDATE") != "1" || filepath.Base(os.Getenv("OPENCODE_DB")) != "opencode.db" {
		return fail("env")
	}
	var cfg struct {
		Keep     string `json:"keep"`
		Provider map[string]struct {
			Options struct {
				BaseURL string `json:"baseURL"`
				Other   string `json:"other"`
			} `json:"options"`
		} `json:"provider"`
	}
	if err := json.Unmarshal([]byte(os.Getenv("OPENCODE_CONFIG_CONTENT")), &cfg); err != nil {
		return fail("config: %v", err)
	}
	if cfg.Keep != "yes" || cfg.Provider["gis"].Options.Other != "kept" {
		return fail("the user's OPENCODE_CONFIG_CONTENT must be merged, not replaced")
	}
	mode := os.Getenv(fakeOpencodeEnv)
	if mode == "exit" {
		fmt.Println("Error: provider not configured")
		return 1
	}
	base := cfg.Provider["gis"].Options.BaseURL
	send := func(body string) {
		req, _ := http.NewRequest(http.MethodPost, base+"/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer sk-test")
		req.Header.Set("User-Agent", "opencode/latest/9.9.9/cli")
		if r, err := http.DefaultClient.Do(req); err == nil {
			r.Body.Close()
		}
	}
	send(`{"messages":[{"role":"system","content":"title"},{"role":"user","content":"hi"}]}`)
	if mode == "notools" {
		time.Sleep(time.Minute)
		return 0
	}
	send(`{"messages":[{"role":"system","content":"intro\n# Rules\n` + strings.Repeat("r", 4000) + `\nInstructions from: /p/AGENTS.md\nbe nice"},{"role":"user","content":"hi"}],` +
		`"tools":[{"type":"function","function":{"name":"read","parameters":{}}},{"type":"function","function":{"name":"docs_search","parameters":{}}}]}`)
	time.Sleep(time.Minute) // a real opencode would exit; the run must kill it anyway
	return 0
}

// seedCaptureSession adds session s1 in dir with a user message and a first
// call of 12500 tokens by gis/m1.
func seedCaptureSession(t *testing.T, dir string) string {
	t.Helper()
	pool, path := fixturePool(t)
	defer pool.Close()
	if _, err := pool.Exec(`INSERT INTO session (id, directory, time_created, time_updated) VALUES ('s1', ?, 1, 1)`, dir); err != nil {
		t.Fatal(err)
	}
	for _, m := range [][]any{
		{"u1", 1000, `{"role":"user"}`},
		{"a1", 2000, `{"role":"assistant","providerID":"gis","modelID":"m1","tokens":{"input":12000,"output":5,"cache":{"read":500,"write":0}}}`},
		{"a2", 3000, `{"role":"assistant","providerID":"gis","modelID":"m1","tokens":{"input":10,"output":5,"cache":{"read":12600,"write":0}}}`},
	} {
		if _, err := pool.Exec(`INSERT INTO message VALUES (?,?,?,?,?)`, m[0], "s1", m[1], m[1], m[2]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(`INSERT INTO part VALUES ('p1','u1','s1',1000,1000,'{"type":"text","text":"fix the bug please"}')`); err != nil {
		t.Fatal(err)
	}
	return path
}

// useFakeOpencode makes the capture run start the test binary in mode.
func useFakeOpencode(t *testing.T, mode string, timeout time.Duration) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	oldExe, oldTimeout := lookExe, captureTimeout
	lookExe = func() (string, error) { return exe, nil }
	captureTimeout = timeout
	t.Cleanup(func() { lookExe, captureTimeout = oldExe, oldTimeout })
	t.Setenv(fakeOpencodeEnv, mode)
	t.Setenv("OPENCODE_CONFIG_CONTENT", `{"keep":"yes","provider":{"gis":{"options":{"other":"kept","baseURL":"http://real.example"}}}}`)
	t.Setenv("OPENCODE_DB", "/must/not/be/used.db")
}

func TestCaptureContext(t *testing.T) {
	dir := t.TempDir()
	p := activateDB(t, seedCaptureSession(t, dir))
	before, err := p.CallContext("a1")
	if err != nil || before == nil || before.Capture != nil || !before.Capturable {
		t.Fatalf("before: %+v %v", before, err)
	}
	useFakeOpencode(t, "ok", 30*time.Second)
	start := time.Now()
	r, err := p.CaptureContext("a1")
	if err != nil || r == nil {
		t.Fatalf("capture: %+v %v", r, err)
	}
	if time.Since(start) > 20*time.Second {
		t.Fatal("the run must end on the tools request, not by timeout")
	}
	if r.Capture == nil || r.Capture.Tool != "opencode" || r.Capture.Version != "9.9.9" || r.Capture.Model != "gis/m1" || r.Capture.Dir != dir {
		t.Fatalf("capture info %+v", r.Capture)
	}
	if r.Ctx != 12500 || provider.SumTokens(r.Items) != 12500 {
		t.Fatalf("ctx %d sum %d", r.Ctx, provider.SumTokens(r.Items))
	}
	var got []string
	for _, it := range r.Items {
		got = append(got, it.Kind+"|"+it.Label)
	}
	want := "user|,system|intro,system|Rules,instructions|/p/AGENTS.md,tools|read,tools|docs_search,hidden|"
	if strings.Join(got, ",") != want {
		t.Fatalf("items %v", got)
	}
	// stored: a plain GET now shows it too
	if again, _ := p.CallContext("a1"); again == nil || again.Capture == nil {
		t.Fatalf("stored capture: %+v", again)
	}
	if r, err := p.CaptureContext("a2"); r != nil || err != nil {
		t.Fatalf("only a first call is captured: %v %v", r, err)
	}
}

// opencode 1.x has no --standalone / --archived; the run must drop them and
// still capture.
func TestCaptureContextV1(t *testing.T) {
	dir := t.TempDir()
	p := activateDB(t, seedCaptureSession(t, dir))
	oldVer := installedVersion
	installedVersion = func() string { return "1.18.31" }
	t.Cleanup(func() { installedVersion = oldVer })
	before, err := p.CallContext("a1")
	if err != nil || before == nil || !before.Capturable {
		t.Fatalf("before: %+v %v", before, err)
	}
	useFakeOpencode(t, "ok", 30*time.Second)
	t.Setenv(fakeOpencodeVersionEnv, "1.18.31")
	t.Setenv(fakeOpencodeArgsEnv, "run -m gis/m1 hi")
	r, err := p.CaptureContext("a1")
	if err != nil || r == nil || r.Capture == nil {
		t.Fatalf("capture: %+v %v", r, err)
	}
	if r.Ctx != 12500 || provider.SumTokens(r.Items) != 12500 {
		t.Fatalf("ctx %d sum %d", r.Ctx, provider.SumTokens(r.Items))
	}
}

// 1.2.9 ignores OPENCODE_DB and would write into the user's DB, so the run
// must refuse it even when the cached UI version still says a supported build.
func TestCaptureContextRefusesOldVersion(t *testing.T) {
	dir := t.TempDir()
	p := activateDB(t, seedCaptureSession(t, dir))
	oldVer := installedVersion
	installedVersion = func() string { return "1.18.31" } // stale cached UI version
	t.Cleanup(func() { installedVersion = oldVer })
	useFakeOpencode(t, "ok", 3*time.Second)
	t.Setenv(fakeOpencodeVersionEnv, "1.2.9") // the executable itself is older
	r, err := p.CaptureContext("a1")
	if err == nil || !strings.Contains(err.Error(), "1.3.0") {
		t.Fatalf("err %v, want the 1.3.0 minimum", err)
	}
	if r != nil {
		t.Fatalf("an unsupported version must not capture: %+v", r)
	}
	if c, _ := capture.Load(toolName, dir); c != nil {
		t.Fatal("an unsupported version stores nothing")
	}
	// the inferred breakdown stays: no capture was recorded
	if again, _ := p.CallContext("a1"); again == nil || again.Capture != nil {
		t.Fatalf("inferred split must remain: %+v", again)
	}
}

// The Capture button is gated on the same minimum, so an old build keeps the
// inferred breakdown and never offers a run.
func TestCaptureButtonOldVersion(t *testing.T) {
	dir := t.TempDir()
	p := activateDB(t, seedCaptureSession(t, dir))
	oldVer := installedVersion
	installedVersion = func() string { return "1.2.9" }
	t.Cleanup(func() { installedVersion = oldVer })
	r, err := p.CallContext("a1")
	if err != nil || r == nil {
		t.Fatalf("context: %+v %v", r, err)
	}
	if r.Capturable {
		t.Fatal("1.2.9 must not offer the Capture button")
	}
	if r.Capture != nil || len(r.Items) == 0 {
		t.Fatalf("the inferred breakdown must remain: %+v", r)
	}
}

func TestCaptureContextFails(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
	}{
		{"exit", "exited"},
		{"notools", "1 request(s) without tools"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			p := activateDB(t, seedCaptureSession(t, dir))
			useFakeOpencode(t, tc.mode, 3*time.Second)
			r, err := p.CaptureContext("a1")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
			if c, _ := capture.Load(toolName, dir); c != nil || r != nil {
				t.Fatal("a failed run stores nothing")
			}
		})
	}
}

func TestCaptureMissingFolder(t *testing.T) {
	p := activateDB(t, seedCaptureSession(t, filepath.Join(t.TempDir(), "gone")))
	useFakeOpencode(t, "ok", 3*time.Second)
	if _, err := p.CaptureContext("a1"); err == nil || !strings.Contains(err.Error(), "no longer exists") {
		t.Fatalf("err %v", err)
	}
}

func TestCaptureEnv(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
		want string
	}{
		{"no user content", []string{"PATH=/bin", "OPENCODE_DB=/x.db"},
			`{"provider":{"gis":{"options":{"baseURL":"http://h"}}}}`},
		{"merged into user content", []string{`OPENCODE_CONFIG_CONTENT={"model":"a/b","provider":{"gis":{"name":"G","options":{"apiKey":"k"}}}}`},
			`{"model":"a/b","provider":{"gis":{"name":"G","options":{"apiKey":"k","baseURL":"http://h"}}}}`},
		{"broken user content is replaced", []string{`OPENCODE_CONFIG_CONTENT={oops`},
			`{"provider":{"gis":{"options":{"baseURL":"http://h"}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, err := captureEnv(tc.env, "gis", "http://h", "/tmp/r/opencode.db")
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for _, kv := range env {
				k, v, _ := strings.Cut(kv, "=")
				if _, dup := got[k]; dup {
					t.Fatalf("%s set twice", k)
				}
				got[k] = v
			}
			if got["OPENCODE_CONFIG_CONTENT"] != tc.want || got["OPENCODE_DB"] != "/tmp/r/opencode.db" || got["OPENCODE_DISABLE_AUTOUPDATE"] != "1" {
				t.Fatalf("env %v", got)
			}
		})
	}
}

func TestUAVersion(t *testing.T) {
	for ua, want := range map[string]string{
		"opencode/latest/2.5.1/cli": "2.5.1",
		"opencode/beta/2.6.0":       "2.6.0",
		"ai-sdk/openai 1.0":         "",
		"":                          "",
	} {
		if got := uaVersion(ua); got != want {
			t.Errorf("uaVersion(%q) = %q, want %q", ua, got, want)
		}
	}
}

func TestStripJSONC(t *testing.T) {
	in := `{
	  // comment with "quote"
	  "url": "http://x//y", /* block */
	  "mcp": {"a": {"enabled": true,},},
	}`
	var v struct {
		URL string                     `json:"url"`
		MCP map[string]json.RawMessage `json:"mcp"`
	}
	if err := json.Unmarshal(stripJSONC([]byte(in)), &v); err != nil || v.URL != "http://x//y" || v.MCP["a"] == nil {
		t.Fatalf("%v %+v", err, v)
	}
}

func TestMCPServers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_CONTENT", `{"mcp":{"fromenv":{}}}`)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".opencode"), 0o755)
	os.WriteFile(filepath.Join(dir, "opencode.jsonc"), []byte(`{"mcp":{"docs":{"type":"local"}, }}`), 0o644)
	os.WriteFile(filepath.Join(dir, ".opencode", "opencode.json"), []byte(`{"mcp":{"docs":{},"jira":{}}}`), 0o644)
	got := strings.Join(sortedCopy(mcpServers(dir)), ",")
	if got != "docs,fromenv,jira" {
		t.Fatalf("servers %s", got)
	}
}

func sortedCopy(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
