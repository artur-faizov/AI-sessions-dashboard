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
	snap     *treeSnap // last built tree, served instantly
	snapBusy bool      // a background rebuild is running
	cfgGen   uint64    // bumped on provider settings changes

	prices priceStore // token prices shared by the page and API clients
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
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(loadHelp(s.dev)))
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
		nodes, err := s.mergedTreeInstant(now, beatsFrom)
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
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(loadI18n(s.dev)))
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
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "max-age=86400")
		w.WriteHeader(http.StatusOK)
		w.Write(b)
	case path == "/":
		w.Header().Set("Link", `</api/help>; rel="help"; type="text/markdown"`)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(loadPage(s.dev)))
	default:
		http.Error(w, "404 Not Found", http.StatusNotFound)
	}
}

// getByID serves the per-session and per-call endpoints. Their id is
// qualified ("<provider>:<own id>"); the provider that owns it answers.
func (s *server) getByID(w http.ResponseWriter, path string) {
	var kind, id string
	for _, k := range []string{"prompt", "calls", "trigger", "context"} {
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
	switch kind {
	case "prompt":
		texts, err := p.SessionPrompt(raw)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"texts": texts})
	case "calls":
		calls, err := p.SessionCalls(raw)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		resp := map[string]any{"calls": qualifiedCalls(name, calls)}
		if sp, ok := p.(provider.SegmentProvider); ok {
			if segs, err := sp.SessionSegments(raw); err == nil && segs != nil {
				resp["segs"] = qualifiedSegs(name, segs)
			}
		}
		writeJSON(w, http.StatusOK, resp)
	case "trigger":
		res, err := p.CallTrigger(raw)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if res == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "message not found"})
			return
		}
		writeJSON(w, http.StatusOK, res)
	case "context":
		cp, ok := p.(provider.ContextProvider)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_supported"})
			return
		}
		res, err := cp.CallContext(raw)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if res == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_available"})
			return
		}
		out := *res
		out.Mid = qualify(name, res.Mid)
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
	nodes, err := s.mergedTreeInstant(now, provider.DefaultBeatsFrom(now))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	n, path := findNode(nodes, id, nil)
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
	case "/api/update/install":
		// a custom header needs a CORS preflight, which this server never grants,
		// so other web pages can't trigger an install
		if r.Header.Get("X-Dashboard") != "1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		s.handleUpdateInstall(w, r)
	default:
		http.Error(w, "404 Not Found", http.StatusNotFound)
	}
}

func statusOf(ok bool) int {
	if ok {
		return http.StatusOK
	}
	return http.StatusBadRequest
}
