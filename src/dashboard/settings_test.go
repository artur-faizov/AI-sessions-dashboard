package dashboard

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
)

func settingsServer(t *testing.T) *httptest.Server {
	t.Helper()
	s := newServer(false, []provider.Provider{newLenient("alpha", "/data/alpha.db")})
	s.settings.path = filepath.Join(t.TempDir(), "cfg", "settings.json")
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv
}

func getPage(t *testing.T, url string) string {
	t.Helper()
	req, _ := http.NewRequest("GET", url+"/", nil)
	req.Header.Set("Accept", "text/html")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func TestSettingsMergeDeleteReplace(t *testing.T) {
	srv := settingsServer(t)
	_, j := httpGet(t, srv.URL+"/api/settings")
	if j["saved"] != false || len(j["items"].(map[string]any)) != 0 {
		t.Fatalf("empty: %v", j)
	}
	if code, j := httpPost(t, srv.URL+"/api/settings", `{"items":{"a":"1","b":"2"}}`); code != 200 || j["ok"] != true {
		t.Fatalf("post: %d %v", code, j)
	}
	httpPost(t, srv.URL+"/api/settings", `{"items":{"a":null,"c":"3"}}`)
	_, j = httpGet(t, srv.URL+"/api/settings")
	items := j["items"].(map[string]any)
	if j["saved"] != true || len(items) != 2 || items["b"] != "2" || items["c"] != "3" {
		t.Fatalf("merge: %v", j)
	}
	httpPost(t, srv.URL+"/api/settings", `{"replace":true,"items":{"d":"4"}}`)
	_, j = httpGet(t, srv.URL+"/api/settings")
	if items := j["items"].(map[string]any); len(items) != 1 || items["d"] != "4" {
		t.Fatalf("replace: %v", j)
	}
	for _, b := range []string{`not json`, `{"items":{"":"x"}}`} {
		if code, _ := httpPost(t, srv.URL+"/api/settings", b); code != 400 {
			t.Fatalf("%s: %d", b, code)
		}
	}
	r, err := http.Post(srv.URL+"/api/settings", "text/plain", strings.NewReader(`{"items":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("non-JSON content type: %d", r.StatusCode)
	}
}

func TestSettingsInlinedIntoPage(t *testing.T) {
	srv := settingsServer(t)
	page := getPage(t, srv.URL)
	if strings.Contains(page, "{{SETTINGS}}") || !strings.Contains(page, `{"items":{},"saved":false}`) {
		t.Fatal("empty settings not inlined")
	}
	httpPost(t, srv.URL+"/api/settings", `{"items":{"ttree-settings":"</script><b>x"}}`)
	page = getPage(t, srv.URL)
	if strings.Contains(page, "</script><b>") || !strings.Contains(page, `"saved":true`) || !strings.Contains(page, `</script>`) {
		t.Fatal("settings not inlined safely")
	}
}

func TestSettingsWithoutStorageFailsSoftly(t *testing.T) {
	srv := apiServer(t)
	if code, _ := httpPost(t, srv.URL+"/api/settings", `{"items":{"a":"1"}}`); code != 503 {
		t.Fatalf("no storage: %d", code)
	}
	if !strings.Contains(getPage(t, srv.URL), `{"items":{},"saved":false}`) {
		t.Fatal("page without storage")
	}
}
