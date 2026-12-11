package dashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	webui "github.com/artur-faizov/token-monitor/src"
	"github.com/artur-faizov/token-monitor/src/provider"
)

// apiServerWith serves ps merged into one view.
func apiServerWith(t *testing.T, ps []provider.Provider) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(newServer(false, ps))
	t.Cleanup(srv.Close)
	return srv
}

// apiServer serves a single lenient, switchable provider with data present.
func apiServer(t *testing.T) *httptest.Server {
	t.Helper()
	return apiServerWith(t, []provider.Provider{newLenient("alpha", "/data/alpha.db")})
}

func httpGet(t *testing.T, url string) (int, map[string]any) {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	return r.StatusCode, body
}

func httpGetRaw(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r, string(b)
}

func httpPost(t *testing.T, url string, body string) (int, map[string]any) {
	t.Helper()
	r, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var out map[string]any
	json.NewDecoder(r.Body).Decode(&out)
	return r.StatusCode, out
}

// missingLenient is a switchable provider whose current path does not exist;
// /data/good.db is the one valid switch target.
func missingLenient() *fakeProvider {
	p := newLenient("alpha", "/no-such-db/api-test.db")
	p.validPaths = map[string]bool{"/data/good.db": true}
	return p
}

func serveOne(t *testing.T, p *fakeProvider) *httptest.Server {
	t.Helper()
	return apiServerWith(t, []provider.Provider{p})
}

// dbSources fetches GET /api/db and returns its sources by provider name.
func dbSources(t *testing.T, url string) map[string]map[string]any {
	t.Helper()
	status, body := httpGet(t, url+"/api/db")
	if status != 200 {
		t.Fatalf("status %d", status)
	}
	out := map[string]map[string]any{}
	list, _ := body["sources"].([]any)
	for _, x := range list {
		m := x.(map[string]any)
		out[m["provider"].(string)] = m
	}
	return out
}

func TestAPIDbReportsNotFoundState(t *testing.T) {
	srv := serveOne(t, missingLenient())
	body := dbSources(t, srv.URL)["alpha"]
	if body == nil || body["found"] != false {
		t.Fatalf("found must be false: %v", body)
	}
	if body["path"] != "/no-such-db/api-test.db" {
		t.Fatalf("path %v", body["path"])
	}
	if e, _ := body["error"].(string); !strings.Contains(e, "/no-such-db/api-test.db") {
		t.Fatalf("error must name the path: %v", body["error"])
	}
	if cands, ok := body["candidates"].([]any); !ok || len(cands) == 0 {
		t.Fatal("candidates missing")
	}
}

func TestAPIDbListsEveryProvider(t *testing.T) {
	a := newLenient("alpha", "/data/alpha.db")
	b := newStrict("beta", "/data/beta", false)
	b.cands = []string{"/must/not/leak"}
	srv := apiServerWith(t, []provider.Provider{a, b})
	src := dbSources(t, srv.URL)
	if len(src) != 2 || src["alpha"]["switchable"] != true || src["alpha"]["enabled"] != true {
		t.Fatalf("sources %v", src)
	}
	if src["beta"]["switchable"] != false || src["beta"]["found"] != false || src["beta"]["path"] != "/data/beta" {
		t.Fatalf("beta %v", src["beta"])
	}
	if c, _ := src["beta"]["candidates"].([]any); len(c) != 0 {
		t.Fatalf("a non-switchable provider offers no candidates: %v", c)
	}
	cands, _ := src["alpha"]["candidates"].([]any)
	if len(cands) != 2 || cands[0] != "/data/alpha.db" || cands[1] != "/default/alpha.db" {
		t.Fatalf("candidates %v", cands)
	}
}

func TestPostDBEnabledSwitchesProviderOutOfTree(t *testing.T) {
	_, _, ps := mergedFixture()
	srv := apiServerWith(t, ps)
	if status, body := httpPost(t, srv.URL+"/api/db", `{"provider": "beta", "enabled": false}`); status != 200 || body["ok"] != true {
		t.Fatalf("switch off: %d %v", status, body)
	}
	if _, raw := httpGetRaw(t, srv.URL+"/api/tree"); strings.Contains(raw, "beta:") || !strings.Contains(raw, "alpha:s1") {
		t.Fatalf("beta must be left out: %s", raw)
	}
	if dbSources(t, srv.URL)["beta"]["enabled"] != false {
		t.Fatal("GET /api/db must report beta off")
	}
	httpPost(t, srv.URL+"/api/db", `{"provider": "beta", "enabled": true}`)
	if _, raw := httpGetRaw(t, srv.URL+"/api/tree"); !strings.Contains(raw, "beta:t1") {
		t.Fatalf("beta must be back: %s", raw)
	}
}

// defaulted is a fakeProvider with an autodetected path for "reset to default".
type defaulted struct{ *fakeProvider }

func (defaulted) DefaultPath() string { return "/data/alpha.db" }

func TestPostDBResetGoesBackToDefault(t *testing.T) {
	p := newLenient("alpha", "/data/alpha.db")
	p.validPaths["/data/other.db"] = true
	srv := apiServerWith(t, []provider.Provider{defaulted{p}})
	httpPost(t, srv.URL+"/api/db", `{"provider": "alpha", "path": "/data/other.db"}`)
	if p.DataPath() != "/data/other.db" {
		t.Fatalf("switch: %s", p.DataPath())
	}
	if src := dbSources(t, srv.URL)["alpha"]; src["default"] != "/data/alpha.db" || src["path"] != "/data/other.db" {
		t.Fatalf("GET /api/db: %v", src)
	}
	status, body := httpPost(t, srv.URL+"/api/db", `{"provider": "alpha", "reset": true}`)
	if status != 200 || body["path"] != "/data/alpha.db" || p.DataPath() != "/data/alpha.db" {
		t.Fatalf("reset: %d %v %s", status, body, p.DataPath())
	}
}

func TestAPIDbNilCandidatesSerializeAsEmptyList(t *testing.T) {
	p := newLenient("alpha", "/data/alpha.db")
	p.cands = nil
	srv := serveOne(t, p)
	if _, raw := httpGetRaw(t, srv.URL+"/api/db"); !strings.Contains(raw, `"candidates":[]`) {
		t.Fatalf("nil candidates must be []: %s", raw)
	}
}

func TestTreeReturnsDBNotFoundWithoutAnyData(t *testing.T) {
	srv := apiServerWith(t, []provider.Provider{missingLenient(), newStrict("beta", "/nope", false)})
	status, body := httpGet(t, srv.URL+"/api/tree")
	if status != 503 || body["error"] != "db_not_found" {
		t.Fatalf("status %d body %v", status, body)
	}
}

func TestTreeReturnsEmptyArrayWithValidDB(t *testing.T) {
	srv := apiServer(t)
	r, body := httpGetRaw(t, srv.URL+"/api/tree")
	if r.StatusCode != 200 {
		t.Fatalf("status %d", r.StatusCode)
	}
	if strings.TrimSpace(body) != "[]" {
		t.Fatalf("body %q", body)
	}
}

func TestPostDBSwitchesToValidPath(t *testing.T) {
	p := missingLenient()
	srv := serveOne(t, p)
	status, body := httpPost(t, srv.URL+"/api/db", `{"provider": "alpha", "path": "/data/good.db"}`)
	if status != 200 || body["ok"] != true {
		t.Fatalf("status %d body %v", status, body)
	}
	if body["path"] != "/data/good.db" || body["provider"] != "alpha" {
		t.Fatalf("body %v", body)
	}
	src := dbSources(t, srv.URL)["alpha"]
	if src["found"] != true || src["path"] != "/data/good.db" {
		t.Fatalf("found %v path %v", src["found"], src["path"])
	}
	if status, _ = httpGet(t, srv.URL+"/api/tree"); status != 200 {
		t.Fatalf("tree status %d", status)
	}
}

func TestPostDBRejectsBadPathWith400(t *testing.T) {
	p := missingLenient()
	srv := serveOne(t, p)
	status, body := httpPost(t, srv.URL+"/api/db", `{"provider": "alpha", "path": "/nope/bad.db"}`)
	if status != 400 || body["ok"] != false {
		t.Fatalf("status %d body %v", status, body)
	}
	if e, _ := body["error"].(string); !strings.Contains(e, "/nope/bad.db") {
		t.Fatalf("error must name the path: %v", body["error"])
	}
	if p.DataPath() != "/no-such-db/api-test.db" {
		t.Fatalf("previous path must stay active, got %s", p.DataPath())
	}
}

func TestPostDBMissingPathRejected(t *testing.T) {
	srv := serveOne(t, missingLenient())
	status, body := httpPost(t, srv.URL+"/api/db", `{"provider": "alpha"}`)
	if status != 400 || body["ok"] != false || body["path"] != nil {
		t.Fatalf("status %d body %v", status, body)
	}
}

func TestPostDBRejectsUnknownOrNonSwitchableProvider(t *testing.T) {
	p := newStrict("beta", "/data/beta", true)
	p.validPaths["/data/other"] = true
	srv := serveOne(t, p)
	status, body := httpPost(t, srv.URL+"/api/db", `{"provider": "beta", "path": "/data/other"}`)
	if status != 400 || body["ok"] != false {
		t.Fatalf("status %d body %v", status, body)
	}
	if body["error"] != "path switching is not supported for the beta provider" {
		t.Fatalf("error %v", body["error"])
	}
	if p.DataPath() != "/data/beta" {
		t.Fatalf("path changed to %s", p.DataPath())
	}
	status, body = httpPost(t, srv.URL+"/api/db", `{"path": "/data/other"}`)
	if status != 400 || !strings.Contains(body["error"].(string), "unknown provider") {
		t.Fatalf("missing provider: %d %v", status, body)
	}
}

func TestPostDBMalformedJSON400(t *testing.T) {
	srv := apiServer(t)
	status, body := httpPost(t, srv.URL+"/api/db", `{not json`)
	if status != 400 || body["error"] != "invalid JSON body" {
		t.Fatalf("status %d body %v", status, body)
	}
}

func TestPostOtherPaths404(t *testing.T) {
	srv := apiServer(t)
	status, _ := httpPost(t, srv.URL+"/api/nope", `{"x":1}`)
	if status != 404 {
		t.Fatalf("status %d", status)
	}
}

func TestProviderIconsServed(t *testing.T) {
	srv := apiServer(t)
	for _, name := range []string{"claude", "codex", "copilot", "opencode", "folder"} {
		r, body := httpGetRaw(t, srv.URL+"/icons/"+name+".svg")
		if r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/svg+xml" || !strings.Contains(body, "<svg") {
			t.Fatalf("%s: status %d type %q", name, r.StatusCode, r.Header.Get("Content-Type"))
		}
	}
	for _, p := range []string{"/icons/nope.svg", "/icons/../index.html", "/icons/CREDITS"} {
		if r, _ := httpGetRaw(t, srv.URL+p); r.StatusCode != 404 {
			t.Fatalf("%s: status %d", p, r.StatusCode)
		}
	}
}

func TestPageAssetsServed(t *testing.T) {
	srv := apiServer(t)
	page := getPage(t, srv.URL)
	refs := regexp.MustCompile(`(?:href|src)="(/(?:css|js)/[^"?]+)\?v=([^"]+)"`).FindAllStringSubmatch(page, -1)
	if len(refs) < 10 {
		t.Fatalf("only %d css/js tags in the page", len(refs))
	}
	for _, m := range refs {
		if m[2] != Version {
			t.Fatalf("%s: cache-buster %q, want %q", m[1], m[2], Version)
		}
		want := "application/javascript; charset=utf-8"
		if strings.HasSuffix(m[1], ".css") {
			want = "text/css; charset=utf-8"
		}
		r, body := httpGetRaw(t, srv.URL+m[1]+"?v="+m[2])
		if r.StatusCode != 200 || r.Header.Get("Content-Type") != want || r.Header.Get("Cache-Control") != "no-store" || len(body) == 0 {
			t.Fatalf("%s: status %d type %q cache %q", m[1], r.StatusCode, r.Header.Get("Content-Type"), r.Header.Get("Cache-Control"))
		}
	}
	for _, p := range []string{"/js/nope.js", "/js/../index.html", "/js/base.css", "/css/base.js", "/js/.js", "/js/", "/css/x/base.css", "/js/..%5Cembed.go.js"} {
		if r, _ := httpGetRaw(t, srv.URL+p); r.StatusCode != 404 {
			t.Fatalf("%s: status %d", p, r.StatusCode)
		}
	}
}

// Every embedded stylesheet and script (src/embed.go embeds css/*.css js/*.js)
// is linked from the shell exactly once, and every link names an embedded file:
// no orphan file that never loads, no tag pointing at nothing.
func TestPageAssetsAllLinked(t *testing.T) {
	var files []string
	for _, g := range []string{"css/*.css", "js/*.js"} {
		m, err := filepath.Glob(filepath.Join("..", filepath.FromSlash(g)))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range m {
			files = append(files, filepath.ToSlash(filepath.Join(filepath.Base(filepath.Dir(p)), filepath.Base(p))))
		}
	}
	if len(files) < 10 {
		t.Fatalf("only %d css/js files found", len(files))
	}
	page := loadPage(false)
	linked := map[string]int{}
	for _, m := range regexp.MustCompile(`(?:href|src)="/((?:css|js)/[^"?]+)`).FindAllStringSubmatch(page, -1) {
		linked[m[1]]++
	}
	for _, f := range files {
		if _, ok := webui.Asset(f); !ok {
			t.Errorf("%s: on disk but not embedded", f)
		}
		if linked[f] != 1 {
			t.Errorf("%s: linked %d times from index.html, want 1", f, linked[f])
		}
		delete(linked, f)
	}
	for f := range linked {
		t.Errorf("index.html links %s, which is not an embedded file", f)
	}
}

func TestRootPageServesHTMLWithVersion(t *testing.T) {
	srv := apiServer(t)
	req, _ := http.NewRequest("GET", srv.URL+"/", nil)
	req.Header.Set("Accept", "text/html") // what browsers send; other clients get the API guide
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	body := string(b)
	if r.StatusCode != 200 {
		t.Fatalf("status %d", r.StatusCode)
	}
	if ct := r.Header.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("content type %q", ct)
	}
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("missing no-store")
	}
	if strings.Contains(body, "{{VERSION}}") {
		t.Fatal("version placeholder not substituted")
	}
	if !strings.Contains(body, Version) {
		t.Fatal("version missing from page")
	}
}

func TestI18nServedWithJSContentType(t *testing.T) {
	srv := apiServer(t)
	r, body := httpGetRaw(t, srv.URL+"/i18n.js")
	if r.StatusCode != 200 {
		t.Fatalf("status %d", r.StatusCode)
	}
	if ct := r.Header.Get("Content-Type"); ct != "application/javascript; charset=utf-8" {
		t.Fatalf("content type %q", ct)
	}
	if !strings.Contains(body, "I18N") || !strings.Contains(body, "en") || !strings.Contains(body, "ru") {
		t.Fatal("i18n content missing")
	}
}

func TestAlertSoundsServed(t *testing.T) {
	srv := apiServer(t)
	for _, name := range []string{"ask", "perm", "done"} {
		r, body := httpGetRaw(t, srv.URL+"/sounds/"+name+".oga")
		if r.StatusCode != 200 {
			t.Fatalf("%s: status %d", name, r.StatusCode)
		}
		if ct := r.Header.Get("Content-Type"); ct != "audio/ogg" {
			t.Fatalf("%s: content type %q", name, ct)
		}
		if !strings.HasPrefix(body, "OggS") {
			t.Fatalf("%s: not an ogg file", name)
		}
	}
	for _, p := range []string{"/sounds/nope.oga", "/sounds/../index.html", "/sounds/CREDITS"} {
		if r, _ := httpGetRaw(t, srv.URL+p); r.StatusCode != 404 {
			t.Fatalf("%s: status %d", p, r.StatusCode)
		}
	}
}

func TestUnknownPath404(t *testing.T) {
	srv := apiServer(t)
	r, _ := httpGetRaw(t, srv.URL+"/nope.html")
	if r.StatusCode != 404 {
		t.Fatalf("status %d", r.StatusCode)
	}
}

func TestAPICallsAndPromptWithSession(t *testing.T) {
	p := newLenient("alpha", "/data/alpha.db")
	p.prompts = map[string][]string{"s1": {"hello"}}
	p.calls = map[string][]provider.CallRec{"s1": {{Mid: "a1", Time: 100, In: 10, Cr: 1, Cw: 2, Out: 5, Reason: 3, Ctx: 13, Hu: provider.TrigText}}}
	p.triggers = map[string]*provider.TriggerResp{"a1": {Case: "user", Time: int64(50), Parts: []any{}}}
	srv := serveOne(t, p)

	status, body := httpGet(t, srv.URL+"/api/prompt/alpha:s1")
	if status != 200 {
		t.Fatalf("status %d", status)
	}
	texts, _ := body["texts"].([]any)
	if len(texts) != 1 || texts[0] != "hello" {
		t.Fatalf("texts %v", texts)
	}

	status, body = httpGet(t, srv.URL+"/api/calls/alpha:s1")
	if status != 200 {
		t.Fatalf("status %d", status)
	}
	calls, _ := body["calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("calls %v", calls)
	}
	c := calls[0].(map[string]any)
	if c["ctx"].(float64) != 13 || c["hu"] != "text" {
		t.Fatalf("call %v", c)
	}

	status, body = httpGet(t, srv.URL+"/api/trigger/alpha:a1")
	if status != 200 || body["case"] != "user" {
		t.Fatalf("trigger status %d body %v", status, body)
	}

	status, body = httpGet(t, srv.URL+"/api/trigger/alpha:nope")
	if status != 404 || body["error"] != "message not found" {
		t.Fatalf("trigger 404: status %d body %v", status, body)
	}

	status, body = httpGet(t, srv.URL+"/api/calls/alpha:nope")
	if status != 500 || body["error"] == nil {
		t.Fatalf("calls error: status %d body %v", status, body)
	}
}

func TestDevModeServesFromDisk(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "index.html"), []byte("<html>dev {{VERSION}}</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "i18n.js"), []byte("dev i18n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "src", "js"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "js", "base.js"), []byte("dev base"), 0o644); err != nil {
		t.Fatal(err)
	}
	old, _ := os.Getwd()
	os.Chdir(dir)
	t.Cleanup(func() { os.Chdir(old) })

	if got := loadPage(true); got != "<html>dev "+Version+"</html>" {
		t.Fatalf("page %q", got)
	}
	if got := loadI18n(true); got != "dev i18n" {
		t.Fatalf("i18n %q", got)
	}
	if got, ok := loadAsset(true, "js/base.js"); !ok || string(got) != "dev base" {
		t.Fatalf("asset %q %v", got, ok)
	}
	// not on disk: the embedded copy
	if got, ok := loadAsset(true, "css/base.css"); !ok || !strings.Contains(string(got), "--bg") {
		t.Fatalf("embedded fallback %v", ok)
	}
}

func TestAPIHelpServedToAgentsAndPageToBrowsers(t *testing.T) {
	srv := apiServer(t)
	for _, p := range []string{"/api/help", "/api", "/llms.txt", "/"} {
		r, body := httpGetRaw(t, srv.URL+p)
		if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/markdown") ||
			!strings.Contains(body, "/api/session/") {
			t.Fatalf("%s: %d %q", p, r.StatusCode, r.Header.Get("Content-Type"))
		}
	}
	req, _ := http.NewRequest("GET", srv.URL+"/", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") || !strings.Contains(string(b), `href="/api/help"`) ||
		!strings.Contains(r.Header.Get("Link"), "/api/help") {
		t.Fatalf("browser did not get the page with the help hint")
	}
}

func TestAPISessionFindsChildByQualifiedAndBareID(t *testing.T) {
	child := &provider.SessionNode{ID: "kid"}
	root := &provider.SessionNode{ID: "root", Children: []*provider.SessionNode{child}}
	nodes := qualifiedTree("alpha", []*provider.SessionNode{root})
	for _, id := range []string{"alpha:kid", "kid"} {
		n, path := findNode(nodes, id, nil)
		if n == nil || n.ID != "alpha:kid" || len(path) != 1 || path[0] != "alpha:root" {
			t.Fatalf("%s: %v %v", id, n, path)
		}
	}
	if n, _ := findNode(nodes, "nope", nil); n != nil {
		t.Fatal("found a missing id")
	}
	if code, _ := httpGet(t, apiServer(t).URL+"/api/session/nope"); code != 404 {
		t.Fatalf("missing session: %d", code)
	}
}

func pricesServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	s := newServer(false, []provider.Provider{newLenient("alpha", "/data/alpha.db")})
	s.prices.path = filepath.Join(t.TempDir(), "cfg", "prices.json")
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv, s.prices.path
}

func TestPricesDefaultsThenMergeThenReset(t *testing.T) {
	srv, path := pricesServer(t)
	_, j := httpGet(t, srv.URL+"/api/prices")
	if j["saved"] != false || j["cost"].(map[string]any)["in"].(map[string]any)["price"] != 4.0 {
		t.Fatalf("defaults: %v", j)
	}
	code, j := httpPost(t, srv.URL+"/api/prices", `{"cost":{"in":{"price":3},"cr":{"on":false}},"mcost":{"m1":{"out":25},"m2":{"in":1}}}`)
	if code != 200 || j["ok"] != true {
		t.Fatalf("post: %d %v", code, j)
	}
	code, j = httpPost(t, srv.URL+"/api/prices", `{"mcost":{"m2":null,"m1":{"in":5}}}`)
	if code != 200 {
		t.Fatalf("merge: %d %v", code, j)
	}
	_, j = httpGet(t, srv.URL+"/api/prices")
	cost, mcost := j["cost"].(map[string]any), j["mcost"].(map[string]any)
	if j["saved"] != true || cost["in"].(map[string]any)["price"] != 3.0 || cost["cr"].(map[string]any)["on"] != false ||
		cost["out"].(map[string]any)["price"] != 20.0 {
		t.Fatalf("cost: %v", cost)
	}
	if _, ok := mcost["m2"]; ok || mcost["m1"].(map[string]any)["out"] != 25.0 || mcost["m1"].(map[string]any)["in"] != 5.0 {
		t.Fatalf("mcost: %v", mcost)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("prices file not written")
	}
	r, _ := httpGetRaw(t, srv.URL+"/api/tree")
	if r.Header.Get("X-Prices-Ver") != j["ver"] {
		t.Fatalf("tree ver %q, prices ver %v", r.Header.Get("X-Prices-Ver"), j["ver"])
	}
	httpPost(t, srv.URL+"/api/prices", `{"reset":true}`)
	_, j = httpGet(t, srv.URL+"/api/prices")
	if len(j["mcost"].(map[string]any)) != 0 || j["cost"].(map[string]any)["in"].(map[string]any)["price"] != 4.0 {
		t.Fatalf("reset: %v", j)
	}
}

func TestPricesReplaceAndValidation(t *testing.T) {
	srv, _ := pricesServer(t)
	httpPost(t, srv.URL+"/api/prices", `{"mcost":{"a":{"in":1},"b":{"in":2}}}`)
	httpPost(t, srv.URL+"/api/prices", `{"replace":true,"mcost":{"c":{"in":3}}}`)
	_, j := httpGet(t, srv.URL+"/api/prices")
	if m := j["mcost"].(map[string]any); len(m) != 1 || m["c"] == nil {
		t.Fatalf("replace: %v", m)
	}
	for _, b := range []string{`{"cost":{"zzz":{"price":1}}}`, `{"cost":{"in":{"price":-1}}}`, `{"mcost":{"a":{"zzz":1}}}`, `not json`} {
		if code, _ := httpPost(t, srv.URL+"/api/prices", b); code != 400 {
			t.Fatalf("%s: %d", b, code)
		}
	}
	r, err := http.Post(srv.URL+"/api/prices", "text/plain", strings.NewReader(`{"reset":true}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("non-JSON content type: %d", r.StatusCode)
	}
}

func TestPricesWithoutStorageFailsSoftly(t *testing.T) {
	srv := apiServer(t)
	if code, _ := httpPost(t, srv.URL+"/api/prices", `{"reset":true}`); code != 503 {
		t.Fatalf("no storage: %d", code)
	}
}
