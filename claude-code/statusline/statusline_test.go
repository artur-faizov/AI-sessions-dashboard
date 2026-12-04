package statusline

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const pricesJSON = `{"cost":{"in":{"on":true,"price":4},"out":{"on":true,"price":20},"reason":{"on":true,"price":20},"cw":{"on":true,"price":5},"cr":{"on":false,"price":0.2}},"mcost":{"opus":{"in":10}},"saved":false,"ver":"0"}`

// a session with two subagents, one of them waiting for a permission
const sessionJSON = `{"session":{"id":"claude:abc","maxctx":120000,"active":true,"state":"busy",
"subtree":{"in":1000000,"out":100000,"reason":0,"cr":5000000,"cw":200000},
"bymodel":{"opus":{"in":1000000,"out":0,"reason":0,"cr":5000000,"cw":0},"haiku":{"in":0,"out":100000,"reason":0,"cr":0,"cw":200000}},
"children":[{"id":"claude:k1","active":true,"state":"perm","children":[]},{"id":"claude:k2","active":false,"state":"idle","children":[]}]},"path":[]}`

// dashboardStub serves /api/prices and /api/session/claude:abc like the dashboard.
func dashboardStub(t *testing.T, delay time.Duration) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/prices":
			w.Write([]byte(pricesJSON))
		case "/api/session/claude:abc":
			w.Write([]byte(sessionJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":"session not found"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func run(t *testing.T, stdin string, env map[string]string, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if code := Main(strings.NewReader(stdin), &out, args, func(k string) string { return env[k] }); code != 0 {
		t.Fatalf("exit %d", code)
	}
	return out.String()
}

const claudeInput = `{"session_id":"abc","model":{"display_name":"Opus"},"context_window":{"total_input_tokens":45200,"context_window_size":200000,"used_percentage":22.6}}`

func TestLineFromDashboard(t *testing.T) {
	srv := dashboardStub(t, 0)
	got := run(t, claudeInput, map[string]string{URLEnv: srv.URL + "/"}, "--no-color", "--link=url")
	// opus: 1M in at the model's 10, cr off; haiku: 100k out at 20 + 200k cw at 5
	want := "ctx 45k/200k 22% · $13.00 · 6.3M tok · 1 subagent: 1 perm · " + srv.URL + "/#session=claude%3Aabc\n"
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestOSC8LinkAndColors(t *testing.T) {
	srv := dashboardStub(t, 0)
	got := run(t, claudeInput, map[string]string{URLEnv: srv.URL})
	if !strings.Contains(got, "\x1b]8;;"+srv.URL+"/#session=claude%3Aabc\a") || !strings.Contains(got, "dashboard ↗") {
		t.Fatalf("no OSC 8 link: %q", got)
	}
	if !strings.Contains(got, yellow+"1 subagent: 1 perm"+reset) {
		t.Fatalf("waiting subagent not highlighted: %q", got)
	}
	if run(t, claudeInput, map[string]string{URLEnv: srv.URL, "NO_COLOR": "1"}, "--link=none") != "ctx 45k/200k 22% · $13.00 · 6.3M tok · 1 subagent: 1 perm\n" {
		t.Fatal("NO_COLOR / --link=none not honored")
	}
}

func TestDashboardOff(t *testing.T) {
	// a port nothing listens on
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	got := run(t, claudeInput, map[string]string{URLEnv: "http://" + addr}, "--no-color")
	if got != "ctx 45k/200k 22% · dashboard off\n" {
		t.Fatalf("got %q", got)
	}
	// garbage in, still one line
	if got := run(t, "not json", map[string]string{URLEnv: "http://" + addr}, "--no-color", "--bogus"); got != "dashboard off\n" {
		t.Fatalf("got %q", got)
	}
}

func TestUnknownSessionAndSlowDashboard(t *testing.T) {
	srv := dashboardStub(t, 0)
	in := `{"session_id":"new","context_window":{"total_input_tokens":null,"used_percentage":null}}`
	got := run(t, in, map[string]string{URLEnv: srv.URL}, "--no-color", "--link=url")
	if got != "not in dashboard yet · "+srv.URL+"/#session=claude%3Anew\n" {
		t.Fatalf("got %q", got)
	}
	slow := dashboardStub(t, 500*time.Millisecond)
	start := time.Now()
	got = run(t, claudeInput, map[string]string{URLEnv: slow.URL}, "--no-color", "--timeout=100ms")
	if time.Since(start) > 400*time.Millisecond || got != "ctx 45k/200k 22% · dashboard off\n" {
		t.Fatalf("got %q after %v", got, time.Since(start))
	}
}

func TestProbesPorts(t *testing.T) {
	srv := dashboardStub(t, 0)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	old := defaultPort
	defaultPort = port
	t.Cleanup(func() { defaultPort = old })
	got := run(t, claudeInput, nil, "--no-color", "--link=url")
	if !strings.HasSuffix(got, " · http://localhost:"+strconv.Itoa(port)+"/#session=claude%3Aabc\n") {
		t.Fatalf("got %q", got)
	}
}

func TestFitDropsLeastImportant(t *testing.T) {
	srv := dashboardStub(t, 0)
	got := run(t, claudeInput, map[string]string{URLEnv: srv.URL, "COLUMNS": "50"}, "--no-color")
	if got != "ctx 45k/200k 22% · $13.00 · 1 subagent: 1 perm\n" {
		t.Fatalf("got %q", got)
	}
}

func TestTokens(t *testing.T) {
	for v, want := range map[int64]string{950: "950", 1500: "1.5k", 2000: "2k", 45200: "45k", 999_999: "1M", 1_250_000: "1.2M", 3_000_000: "3M", 120_400_000: "120M", 1_086_800_000: "1.1B"} {
		if got := tokens(v); got != want {
			t.Errorf("tokens(%d) = %q, want %q", v, got, want)
		}
	}
}
