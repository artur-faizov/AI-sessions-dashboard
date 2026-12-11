package capture

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestListenerRecordsAndRefuses(t *testing.T) {
	out := t.TempDir()
	ln, err := Listen(out)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if !strings.HasPrefix(ln.URL(), "http://127.0.0.1:") {
		t.Fatalf("url %s", ln.URL())
	}
	post := func(body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, ln.URL()+"/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer sk-secret")
		req.Header.Set("X-Api-Key", "sk-secret")
		req.Header.Set("User-Agent", "opencode/latest/9.9.9/cli")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, r.Body)
		r.Body.Close()
		return r
	}
	if r := post(`{"messages":[{"role":"user","content":"title"}]}`); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", r.StatusCode)
	}
	select {
	case <-ln.Tools():
		t.Fatal("a request without tools is not the first call")
	default:
	}
	post(`{"messages":[],"tools":[{"type":"function","function":{"name":"read"}}]}`)
	post(`{"messages":[],"tools":[{"type":"function","function":{"name":"retry"}}]}`)
	select {
	case req := <-ln.Tools():
		if !strings.Contains(string(req.Body), `"read"`) || req.Headers["Authorization"] != "***" || req.Headers["X-Api-Key"] != "***" {
			t.Fatalf("first tools request %+v", req)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no tools request signalled")
	}
	r, err := http.Get(ln.URL() + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || !strings.Contains(string(b), `"data":[]`) {
		t.Fatalf("models: %d %s", r.StatusCode, b)
	}
	if n := len(ln.Requests()); n != 4 {
		t.Fatalf("%d requests recorded, want 4", n)
	}
	files, _ := filepath.Glob(filepath.Join(out, "*"))
	if len(files) != 7 { // 4 meta + 3 bodies (the GET has none)
		t.Fatalf("files %v", files)
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), "sk-secret") {
			t.Fatalf("%s holds a credential", f)
		}
	}
	meta, _ := os.ReadFile(filepath.Join(out, "02-POST_chat_completions.meta.json"))
	if !strings.Contains(string(meta), `"User-Agent": "opencode/latest/9.9.9/cli"`) {
		t.Fatalf("meta %s", meta)
	}
}

func TestSafeHeaders(t *testing.T) {
	h := http.Header{"Cookie": {"a=b"}, "X-Auth-Token": {"t"}, "Accept": {"*/*"}, "Proxy-Authorization": {"p"}}
	got := SafeHeaders(h)
	if got["Cookie"] != "***" || got["X-Auth-Token"] != "***" || got["Proxy-Authorization"] != "***" || got["Accept"] != "*/*" {
		t.Fatalf("%v", got)
	}
}
