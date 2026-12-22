package dashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	webui "github.com/artur-faizov/token-monitor/src"
	"github.com/artur-faizov/token-monitor/src/provider"
)

type server struct {
	dev       bool
	providers []provider.Provider // served together, in priority order

	mu  sync.RWMutex
	off map[string]bool // providers switched off in the settings

	snapMu   sync.Mutex
	snap     *treeSnap     // last built tree, reused for snapMaxAgeMS
	snapWait chan struct{} // closed when the running build ends; nil when idle
	snapSeq  uint64        // number of the latest build started
	cfgGen   uint64        // bumped on provider settings changes

	prices    priceStore    // token prices shared by the page and API clients
	settings  settingsStore // the page's settings, the same on every port
	linksPath string        // optional, read-only session links recorded by a launcher
	tasksPath string        // optional, read-only task tags recorded by a launcher

	turnTexts   turnTextCache // /api/turns texts of finished calls
	turnFlights turnFlights   // /api/turns computations in progress
}

func newServer(dev bool, providers []provider.Provider) *server {
	return &server{dev: dev, providers: providers, off: map[string]bool{}}
}

// enabled reports whether the provider named name is part of the merged tree.
func (s *server) enabled(name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return !s.off[name]
}

func (s *server) setEnabled(name string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on {
		delete(s.off, name)
	} else {
		s.off[name] = true
	}
	s.bumpCfg()
}

func writeJSON(w http.ResponseWriter, code int, obj any) {
	body, err := json.Marshal(obj)
	if err != nil {
		http.Error(w, "json error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	w.Write(body)
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleGet(w, r)
	case http.MethodPost:
		s.handlePost(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *server) handleGet(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	// the API guide for AI agents and scripts; "/" serves it too to any client
	// that does not ask for HTML (curl, fetch tools), browsers get the page
	if path == "/api/help" || path == "/api" || path == "/api/" || path == "/llms.txt" ||
		(path == "/" && !strings.Contains(r.Header.Get("Accept"), "text/html")) {
		writeBody(w, "text/markdown; charset=utf-8", "no-store", []byte(loadHelp(s.dev)))
		return
	}
	if strings.HasPrefix(path, "/api/usage/") {
		s.getUsage(w, strings.TrimPrefix(path, "/api/usage/"))
		return
	}
	if strings.HasPrefix(path, "/api/session/") {
		s.getSession(w, r, strings.TrimPrefix(path, "/api/session/"))
		return
	}
	if path == "/api/prices" {
		s.getPrices(w)
		return
	}
	if path == "/api/settings" {
		s.getSettings(w)
		return
	}
	if path == "/api/browse" {
		s.getBrowse(w, r)
		return
	}
	if path == "/api/db" {
		s.getDB(w)
		return
	}
	if path == "/api/update" {
		s.handleUpdate(w, r)
		return
	}
	if path == "/api/tree" {
		// lets an open page notice prices changed through the API
		_, _, ver := s.prices.load()
		w.Header().Set("X-Prices-Ver", ver)
		if len(s.available()) == 0 {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "db_not_found"})
			return
		}
		now := time.Now().UnixMilli()
		// ?beats=<ms>: the ECG start the UI needs (the selected period's start)
		beatsFrom := provider.DefaultBeatsFrom(now)
		if v, err := strconv.ParseInt(r.URL.Query().Get("beats"), 10, 64); err == nil && v > 0 && v < beatsFrom {
			beatsFrom = v
		}
		nodes, err := s.mergedTreeFresh(now, beatsFrom, snapMaxAgeMS)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, nodes)
		return
	}
	if strings.HasPrefix(path, "/api/") {
		s.getByID(w, path)
		return
	}
	switch {
	case path == "/i18n.js":
		writeBody(w, "application/javascript; charset=utf-8", "no-store", []byte(loadI18n(s.dev)))
	case assetType(path) != "":
		// the page's stylesheets and scripts: no-store like the page and i18n.js
		b, ok := loadAsset(s.dev, path[1:])
		if !ok {
			http.Error(w, "404 Not Found", http.StatusNotFound)
			return
		}
		writeBody(w, assetType(path), "no-store", b)
	case strings.HasPrefix(path, "/sounds/") && !strings.Contains(path[len("/sounds/"):], "/"):
		b, ok := webui.Sound(path[len("/sounds/"):])
		if !ok {
			http.Error(w, "404 Not Found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "audio/ogg")
		w.Header().Set("Cache-Control", "max-age=86400")
		// ServeContent: Content-Length and Range requests, which media elements use
		http.ServeContent(w, r, path, time.Time{}, bytes.NewReader(b))
	case strings.HasPrefix(path, "/icons/") && !strings.Contains(path[len("/icons/"):], "/"):
		b, ok := webui.Icon(path[len("/icons/"):])
		if !ok {
			http.Error(w, "404 Not Found", http.StatusNotFound)
			return
		}
		writeBody(w, "image/svg+xml", "max-age=86400", b)
	case path == "/":
		w.Header().Set("Link", `</api/help>; rel="help"; type="text/markdown"`)
		writeBody(w, "text/html; charset=utf-8", "no-store", []byte(strings.Replace(loadPage(s.dev), "{{SETTINGS}}", s.settings.pageJSON(), 1)))
	default:
		http.Error(w, "404 Not Found", http.StatusNotFound)
	}
}

// assetType is the Content-Type of a page asset path (/css/<name>.css or
// /js/<name>.js, one level deep), "" for anything else.
func assetType(path string) string {
	for _, a := range [...]struct{ dir, ext, typ string }{
		{"/css/", ".css", "text/css; charset=utf-8"},
		{"/js/", ".js", "application/javascript; charset=utf-8"},
	} {
		if name, ok := strings.CutPrefix(path, a.dir); ok && len(name) > len(a.ext) &&
			strings.HasSuffix(name, a.ext) && !strings.ContainsAny(name, `/\`) {
			return a.typ
		}
	}
	return ""
}

// writeBody sends b as a 200 response with the given content type and caching.
func writeBody(w http.ResponseWriter, contentType, cacheControl string, b []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", cacheControl)
	w.WriteHeader(http.StatusOK)
	w.Write(b)
}

// getByID serves the per-session and per-call endpoints. Their id is
// qualified ("<provider>:<own id>"); the provider that owns it answers.
func (s *server) getByID(w http.ResponseWriter, path string) {
	var kind, id string
	for _, k := range []string{"prompt", "calls", "turns", "trigger", "context"} {
		if strings.HasPrefix(path, "/api/"+k+"/") {
			kind, id = k, strings.TrimPrefix(path, "/api/"+k+"/")
			break
		}
	}
	if kind == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown endpoint, see /api/help"})
		return
	}
	p, raw := s.route(id)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown provider in id " + id})
		return
	}
	if err := p.Available(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "db_not_found", "path": p.DataPath()})
		return
	}
	name := p.Name()
	var out any
	var err error
	miss := ""
	switch kind {
	case "prompt":
		var texts []string
		if texts, err = p.SessionPrompt(raw); err == nil {
			out = map[string]any{"texts": texts}
		}
	case "calls":
		var calls []provider.CallRec
		if calls, err = p.SessionCalls(raw); err == nil {
			resp := map[string]any{"calls": qualifiedCalls(name, calls)}
			if sp, ok := p.(provider.SegmentProvider); ok {
				if segs, serr := sp.SessionSegments(raw); serr == nil && segs != nil {
					resp["segs"] = qualifiedSegs(name, segs)
				}
			}
			out = resp
		}
	case "turns":
		var turns []Turn
		if turns, err = s.turns(p, raw); err == nil {
			out = map[string]any{"turns": turns}
		}
	case "trigger":
		var res *provider.TriggerResp
		if res, err = p.CallTrigger(raw); err == nil && res == nil {
			miss = "message not found"
		} else if err == nil {
			out = res
		}
	case "context":
		cp, ok := p.(provider.ContextProvider)
		if !ok {
			miss = "not_supported"
			break
		}
		var res *provider.ContextResp
		if res, err = cp.CallContext(raw); err == nil {
			if res == nil {
				miss = "not_available"
				break
			}
			o := *res
			o.Mid = qualify(name, res.Mid)
			out = o
		}
	}
	switch {
	case miss != "":
		writeJSON(w, http.StatusNotFound, map[string]any{"error": miss})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

// getSession serves one tree node by id (qualified, or bare to search every
// provider) with the ids of its ancestors, root first.
func (s *server) getSession(w http.ResponseWriter, r *http.Request, id string) {
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "session id required, see /api/help"})
		return
	}
	now := time.Now().UnixMilli()
	nodes, err := s.mergedTreeFresh(now, provider.DefaultBeatsFrom(now), snapMaxAgeMS)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	n, path := findNode(nodes, id, nil)
	if n == nil {
		// a session started since the reused snapshot: look again in a new build
		if nodes, err = s.mergedTreeFresh(now, provider.DefaultBeatsFrom(now), -1); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		n, path = findNode(nodes, id, nil)
	}
	if n == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "session not found: " + id})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": n, "path": path})
}

// findNode returns the node whose id is id, or whose own id (after the
// provider prefix) is id, and the ids of its ancestors.
func findNode(nodes []*provider.SessionNode, id string, anc []string) (*provider.SessionNode, []string) {
	for _, n := range nodes {
		if n.ID == id || strings.TrimPrefix(n.ID, n.Prov+idSep) == id {
			return n, append([]string{}, anc...)
		}
		if f, p := findNode(n.Children, id, append(anc, n.ID)); f != nil {
			return f, p
		}
	}
	return nil, nil
}

func (s *server) handlePost(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/export":
		s.postExport(w, r)
	case "/api/db":
		s.postDB(w, r)
	case "/api/prices":
		// JSON only: a cross-site form can't send it without a CORS preflight
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"ok": false, "error": "content type must be application/json"})
			return
		}
		s.postPrices(w, r)
	case "/api/settings":
		// JSON only, as /api/prices
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"ok": false, "error": "content type must be application/json"})
			return
		}
		s.postSettings(w, r)
	case "/api/update/install":
		// a custom header needs a CORS preflight, which this server never grants,
		// so other web pages can't trigger an install
		if r.Header.Get("X-Dashboard") != "1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		s.handleUpdateInstall(w, r)
	default:
		if strings.HasPrefix(r.URL.Path, "/api/capture/") {
			// it starts a process: same guard as /api/update/install (a JSON
			// content type needs a CORS preflight as well)
			if r.Header.Get("X-Dashboard") != "1" && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			s.postCapture(w, strings.TrimPrefix(r.URL.Path, "/api/capture/"))
			return
		}
		http.Error(w, "404 Not Found", http.StatusNotFound)
	}
}

// postCapture captures the real prefix of one AI call (qualified id) by a
// test run of its tool and answers like GET /api/context with the refreshed
// composition. GET /api/context never starts a run.
func (s *server) postCapture(w http.ResponseWriter, id string) {
	p, raw := s.route(id)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown provider in id " + id})
		return
	}
	if err := p.Available(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "db_not_found", "path": p.DataPath()})
		return
	}
	cp, ok := p.(provider.ContextCapturer)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_supported"})
		return
	}
	res, err := cp.CaptureContext(raw)
	switch {
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	case res == nil:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_available"})
	default:
		o := *res
		o.Mid = qualify(p.Name(), res.Mid)
		writeJSON(w, http.StatusOK, o)
	}
}
