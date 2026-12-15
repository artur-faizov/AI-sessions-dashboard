package opencode

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
	"github.com/artur-faizov/token-monitor/src/provider/capture"
)

// A capture run starts opencode headless in the session's folder with the
// provider of its first call pointed at a capture.Listener:
//
//	opencode run [--standalone --archived] -m <provider>/<model> "hi"
//
// (--standalone --archived are 2.x flags; a 1.x run starts its own server
// anyway and OPENCODE_DB keeps its session out of the user's DB — but only
// 1.3.0 and later honor OPENCODE_DB, see captureSupported.)
// The override lives only in that process's environment: the user's config,
// DB and background service are never touched. OPENCODE_CONFIG_CONTENT is
// merged over the user's config, so only provider.<id>.options.baseURL
// changes and the run gets the same instructions, skills, agents and MCP
// servers as a real session there. OPENCODE_DB points at a throwaway DB, so
// the run leaves no session behind. opencode 2.5.1 sends two requests (title
// generation without tools, then the first call) and exits on the 400.

var (
	// lookExe finds the opencode executable; tests swap in a fake.
	lookExe = findExe
	// captureTimeout bounds one run; the real one takes about 3 s.
	captureTimeout = 60 * time.Second
	// dirLocks serializes runs per folder: two runs at once would race on
	// the stored capture and double the work.
	dirLocks sync.Map // clean folder path -> *sync.Mutex
)

var _ provider.ContextCapturer = (*Provider)(nil)

// CaptureContext captures the prefix of a session's first call by a test run
// in its folder, stores it and returns the refreshed composition; nil, nil
// when mid is not a session's first call.
func (p *Provider) CaptureContext(mid string) (*provider.ContextResp, error) {
	var dir, prov, model string
	var ok bool
	err := p.withPool(func(pool *sql.DB) error {
		st, err := openStore(pool)
		if err != nil {
			return err
		}
		var m msg
		if m, _, ok, err = firstCall(st, mid); err != nil || !ok {
			return err
		}
		prov, _ = m.d["providerID"].(string)
		model, _ = m.d["modelID"].(string)
		dir, err = st.sessionDir(m.sid)
		return err
	})
	// the run takes seconds: it must not hold the pool's read lock
	if err != nil || !ok {
		return nil, err
	}
	c, err := RunCapture(dir, prov, model)
	if err != nil {
		return nil, err
	}
	if err := capture.Save(c); err != nil {
		return nil, err
	}
	return p.CallContext(mid)
}

// RunCapture runs opencode once in dir with the model prov/model and parses
// its first request with tools. It does not store the capture (cmd/tap uses
// it for debugging).
func RunCapture(dir, prov, model string) (*capture.Capture, error) {
	if prov == "" || model == "" {
		return nil, errors.New("the provider and model of this call are not recorded")
	}
	if dir == "" {
		return nil, errors.New("the session's folder is not recorded")
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("the session's folder %s no longer exists", dir)
	}
	mu, _ := dirLocks.LoadOrStore(filepath.Clean(dir), &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()

	exe, err := lookExe()
	if err != nil {
		return nil, err
	}
	// fresh, not installedVersion(): the cached UI version may be verTTL old
	exeVer := exeVersion(exe)
	if !captureSupported(exeVer) {
		return nil, fmt.Errorf("capture needs opencode %d.%d.0 or later, found %q", minCaptureMajor, minCaptureMinor, exeVer)
	}
	ln, err := capture.Listen("")
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	tmp, err := os.MkdirTemp("", "ai-dash-capture-")
	if err != nil {
		return nil, err
	}
	defer removeAll(tmp)
	env, err := captureEnv(os.Environ(), prov, ln.URL(), filepath.Join(tmp, "opencode.db"))
	if err != nil {
		return nil, err
	}

	args := append([]string{"run"}, captureRunFlags(exeVer)...)
	args = append(args, "-m", prov+"/"+model, "hi")
	cmd := exec.Command(exe, args...)
	cmd.Dir, cmd.Env = dir, env
	var out tailBuf
	cmd.Stdout, cmd.Stderr = &out, &out
	capture.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start opencode: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	var req capture.Request
	got, done := false, false
	timer := time.NewTimer(captureTimeout)
	defer timer.Stop()
	select {
	case req = <-ln.Tools():
		got = true
	case werr := <-exited:
		done = true
		// the listener records a request before it answers, so one sent
		// before the exit is already there
		select {
		case req = <-ln.Tools():
			got = true
		default:
			return nil, runError(fmt.Sprintf("opencode exited (%v) before sending a request with tools", werr), prov, ln, &out)
		}
	case <-timer.C:
	}
	if !done {
		capture.KillTree(cmd)
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
		}
	}
	if !got {
		return nil, runError(fmt.Sprintf("no request with tools within %s", captureTimeout), prov, ln, &out)
	}

	opt := capture.Options{MCPServers: mcpServers(dir)}
	format, items, err := capture.Parse(req.Path, req.Body, opt)
	if err != nil {
		return nil, fmt.Errorf("provider %q: cannot read its request to %s: %w", prov, req.Path, err)
	}
	ver := uaVersion(req.Headers["User-Agent"])
	if ver == "" {
		ver = exeVersion(exe)
	}
	return &capture.Capture{
		Time: time.Now().UnixMilli(), Tool: toolName, Version: ver,
		Provider: prov, Model: model, Dir: dir, Format: format, Items: items,
	}, nil
}

// runError explains a run that captured nothing: how many requests did
// reach the listener and the end of opencode's output.
func runError(what, prov string, ln *capture.Listener, out *tailBuf) error {
	msg := what
	if n := len(ln.Requests()); n == 0 {
		msg += fmt.Sprintf("; nothing reached the fake API: provider %q may not take a baseURL override", prov)
	} else {
		msg += fmt.Sprintf("; %d request(s) without tools reached the fake API", n)
	}
	if s := out.String(); s != "" {
		msg += "; opencode said: " + s
	}
	return errors.New(msg)
}

// captureEnv is env with the capture overrides: the provider's baseURL set
// in OPENCODE_CONFIG_CONTENT (merged into a JSON object the user already
// exports there), a throwaway OPENCODE_DB and no auto-update.
func captureEnv(env []string, prov, baseURL, db string) ([]string, error) {
	content := map[string]any{}
	var out []string
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case "OPENCODE_CONFIG_CONTENT":
			json.Unmarshal([]byte(v), &content)
			if content == nil {
				content = map[string]any{}
			}
		case "OPENCODE_DB", "OPENCODE_DISABLE_AUTOUPDATE":
		default:
			out = append(out, kv)
		}
	}
	opts := subMap(subMap(subMap(content, "provider"), prov), "options")
	opts["baseURL"] = baseURL
	b, err := json.Marshal(content)
	if err != nil {
		return nil, err
	}
	return append(out, "OPENCODE_CONFIG_CONTENT="+string(b), "OPENCODE_DB="+db, "OPENCODE_DISABLE_AUTOUPDATE=1"), nil
}

// subMap returns m[key] as an object, creating it (or replacing a non-object).
func subMap(m map[string]any, key string) map[string]any {
	if s, ok := m[key].(map[string]any); ok {
		return s
	}
	s := map[string]any{}
	m[key] = s
	return s
}

// findExe finds opencode in PATH. On Windows that is npm's opencode.cmd
// shim; the exe it starts is used directly when it is where npm puts it, so
// the run has no cmd.exe in between.
func findExe() (string, error) {
	p, err := exec.LookPath("opencode")
	if err != nil {
		return "", errors.New("opencode executable not found in PATH")
	}
	if runtime.GOOS == "windows" {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".cmd", ".bat", ".ps1", "":
			real := filepath.Join(filepath.Dir(p), "node_modules", "@opencode", "cli", "bin", "opencode.exe")
			if fi, err := os.Stat(real); err == nil && !fi.IsDir() {
				return real, nil
			}
		}
	}
	return p, nil
}

// uaVersion takes the version from opencode's User-Agent,
// "opencode/<channel>/<version>/<client>".
func uaVersion(ua string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(ua), " ")
	f := strings.Split(first, "/")
	if len(f) >= 3 && f[0] == "opencode" {
		return f[2]
	}
	return ""
}

// exeVersion asks the executable itself; "" when it does not answer.
func exeVersion(exe string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--version")
	capture.Detach(cmd)
	b, err := cmd.Output()
	if err != nil {
		return ""
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

// removeAll deletes the run's temp dir. On Windows the killed process may
// hold its DB open for a moment, so it retries for a few seconds.
func removeAll(dir string) {
	for i := 0; i < 20; i++ {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// tailBuf keeps the last bytes of a process's output for error messages.
type tailBuf struct {
	mu sync.Mutex
	b  []byte
}

const tailMax = 600

func (t *tailBuf) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 4*tailMax {
		t.b = append([]byte(nil), t.b[len(t.b)-tailMax:]...)
	}
	return len(p), nil
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// String is the output's tail without colors, on one line.
func (t *tailBuf) String() string {
	t.mu.Lock()
	b := bytes.ToValidUTF8(t.b, nil)
	t.mu.Unlock()
	s := strings.Join(strings.Fields(ansiRe.ReplaceAllString(string(b), "")), " ")
	if r := []rune(s); len(r) > tailMax {
		s = "…" + string(r[len(r)-tailMax:])
	}
	return s
}

// mcpServers lists the MCP server names configured for dir, read (never
// written) from the global config, the project configs from dir up and
// OPENCODE_CONFIG(_CONTENT). They tell MCP tools ("<server>_<tool>") from
// built-in ones; a file that does not parse is skipped.
func mcpServers(dir string) []string {
	var files []string
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cfg = filepath.Join(home, ".config")
		}
	}
	names := []string{"config.json", "opencode.json", "opencode.jsonc"}
	if cfg != "" {
		for _, n := range names {
			files = append(files, filepath.Join(cfg, "opencode", n))
		}
	}
	if f := os.Getenv("OPENCODE_CONFIG"); f != "" {
		files = append(files, f)
	}
	for d := filepath.Clean(dir); ; {
		for _, n := range names[1:] {
			files = append(files, filepath.Join(d, n), filepath.Join(d, ".opencode", n))
		}
		up := filepath.Dir(d)
		if up == d {
			break
		}
		d = up
	}
	seen := map[string]bool{}
	var out []string
	add := func(b []byte) {
		var c struct {
			MCP map[string]json.RawMessage `json:"mcp"`
		}
		if json.Unmarshal(stripJSONC(b), &c) != nil {
			return
		}
		for name := range c.MCP {
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil {
			add(b)
		}
	}
	if s := os.Getenv("OPENCODE_CONFIG_CONTENT"); s != "" {
		add([]byte(s))
	}
	return out
}

var trailingComma = regexp.MustCompile(`,(\s*[}\]])`)

// stripJSONC drops // and /* */ comments outside strings and trailing commas.
func stripJSONC(b []byte) []byte {
	var out []byte
	inStr := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case inStr:
			out = append(out, c)
			if c == '\\' && i+1 < len(b) {
				i++
				out = append(out, b[i])
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
			out = append(out, c)
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
			if i < len(b) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			end := bytes.Index(b[i+2:], []byte("*/"))
			if end < 0 {
				return out
			}
			i += end + 3
		default:
			out = append(out, c)
		}
	}
	return trailingComma.ReplaceAll(out, []byte("$1"))
}
