// Package capture records the request an AI coding tool sends to its model
// API and splits it into context items: the exact prefix (system prompt,
// instruction files, tool schemas) that the tool's own session store lacks.
//
// The tool is pointed at a Listener on 127.0.0.1 instead of its API. The
// Listener records every request and answers with a non-retryable error, so
// the tool exits at once: no tokens are spent, nothing leaves the machine
// and no API key is needed. See docs/prefix-capture.md.
package capture

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// maxBody caps one recorded request body; real prefixes are well below it.
const maxBody = 32 << 20

// Request is one request a Listener received. Credential headers are masked.
type Request struct {
	Time    time.Time         `json:"time"`
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   string            `json:"query,omitempty"`
	Headers map[string]string `json:"headers"`
	Body    []byte            `json:"-"`
}

// HasTools reports whether the body is a JSON object with a non-empty tools
// array: the real first call of an agent, not a title or quota request.
func (r Request) HasTools() bool {
	var probe struct {
		Tools []json.RawMessage `json:"tools"`
	}
	return json.Unmarshal(r.Body, &probe) == nil && len(probe.Tools) > 0
}

// Listener is a record-only fake model API on a free 127.0.0.1 port.
type Listener struct {
	ln    net.Listener
	srv   *http.Server
	out   string // "" = keep requests in memory only
	tools chan Request

	mu   sync.Mutex
	reqs []Request
}

// Listen starts a Listener on 127.0.0.1:0. When out is not empty every
// request is also written there as NN-METHOD_path.meta.json (method, path,
// masked headers) and NN-METHOD_path.body.json, for debugging (cmd/tap).
func Listen(out string) (*Listener, error) {
	if out != "" {
		if err := os.MkdirAll(out, 0o755); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	l := &Listener{ln: ln, out: out, tools: make(chan Request, 1)}
	l.srv = &http.Server{Handler: l, ReadHeaderTimeout: 10 * time.Second}
	go l.srv.Serve(ln)
	return l, nil
}

// URL is the base URL to give the tool, without a trailing slash.
func (l *Listener) URL() string { return "http://" + l.ln.Addr().String() }

// Tools receives the first request whose body carries tools.
func (l *Listener) Tools() <-chan Request { return l.tools }

// Requests returns every request recorded so far, in arrival order.
func (l *Listener) Requests() []Request {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Request(nil), l.reqs...)
}

// Close stops listening and drops open connections.
func (l *Listener) Close() error { return l.srv.Close() }

func (l *Listener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, maxBody))
	req := Request{
		Time: time.Now(), Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery,
		Headers: SafeHeaders(r.Header), Body: body,
	}
	l.mu.Lock()
	l.reqs = append(l.reqs, req)
	n := len(l.reqs)
	l.mu.Unlock()
	if l.out != "" {
		l.save(n, req)
	}

	w.Header().Set("Content-Type", "application/json")
	// model lists (some SDKs probe them first) get an empty list, not an error
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
		io.WriteString(w, `{"object":"list","data":[]}`)
		return
	}
	// 400 with an invalid_request_error: OpenAI and Anthropic SDKs and the
	// tools on top of them treat it as final and do not retry
	w.WriteHeader(http.StatusBadRequest)
	io.WriteString(w, `{"type":"error","error":{"message":"prefix capture: request recorded, not forwarded","type":"invalid_request_error","code":"prefix_capture"}}`)

	if req.HasTools() {
		select {
		case l.tools <- req:
		default: // only the first one counts; later ones are retries
		}
	}
}

func (l *Listener) save(n int, req Request) {
	name := fmt.Sprintf("%02d-%s%s", n, req.Method, strings.ReplaceAll(req.Path, "/", "_"))
	if mb, err := json.MarshalIndent(req, "", "  "); err == nil {
		os.WriteFile(filepath.Join(l.out, name+".meta.json"), mb, 0o644)
	}
	if len(req.Body) > 0 {
		os.WriteFile(filepath.Join(l.out, name+".body.json"), req.Body, 0o644)
	}
}

// credentialHeaders are masked: the record must never hold a secret.
var credentialHeaders = map[string]bool{
	"authorization": true, "proxy-authorization": true, "x-api-key": true,
	"api-key": true, "cookie": true, "x-goog-api-key": true,
}

// SafeHeaders flattens h with credentials replaced by "***"; the rest (user
// agent, session ids) tells the client and its version.
func SafeHeaders(h http.Header) map[string]string {
	m := map[string]string{}
	for k, v := range h {
		lk := strings.ToLower(k)
		if credentialHeaders[lk] || strings.Contains(lk, "token") || strings.Contains(lk, "secret") {
			m[k] = "***"
		} else {
			m[k] = strings.Join(v, ", ")
		}
	}
	return m
}
