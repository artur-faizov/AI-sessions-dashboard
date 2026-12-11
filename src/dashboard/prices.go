package dashboard

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// Token prices ($ per 1M tokens) the page computes costs with. They live in
// one JSON file in the user's config dir so scripts and AI agents can read and
// change them through the API; the page keeps a localStorage copy and falls
// back to it when the file can't be written.

var priceFields = []string{"in", "out", "reason", "cw", "cr"}

// priceField is one token kind: counted in the cost or not, and its price.
type priceField struct {
	On    bool    `json:"on"`
	Price float64 `json:"price"`
}

type prices struct {
	Cost  map[string]priceField         `json:"cost"`
	MCost map[string]map[string]float64 `json:"mcost"`
}

// defaultPrices must match COST_DEF in src/js/base.js.
func defaultPrices() prices {
	return prices{Cost: map[string]priceField{
		"in": {true, 4}, "out": {true, 20}, "reason": {true, 20}, "cw": {true, 5}, "cr": {true, 0.2},
	}, MCost: map[string]map[string]float64{}}
}

type priceStore struct {
	mu   sync.Mutex
	path string // "" = no storage (the page keeps its own copy)
}

// defaultPricesPath is <user config dir>/ai-sessions-dashboard/prices.json.
func defaultPricesPath() string {
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "ai-sessions-dashboard", "prices.json")
}

// load returns the stored prices (defaults filled in), whether a file exists,
// and its version: the file's mtime in ns, "0" when there is none.
func (ps *priceStore) load() (prices, bool, string) {
	p := defaultPrices()
	if ps.path == "" {
		return p, false, "0"
	}
	b, err := os.ReadFile(ps.path)
	if err != nil {
		return p, false, "0"
	}
	var saved prices
	if json.Unmarshal(b, &saved) != nil {
		return p, false, "0"
	}
	for _, k := range priceFields {
		if f, ok := saved.Cost[k]; ok && validPrice(f.Price) {
			p.Cost[k] = f
		}
	}
	for m, f := range saved.MCost {
		if clean := cleanModelPrices(f); len(clean) > 0 {
			p.MCost[m] = clean
		}
	}
	return p, true, ps.version()
}

func (ps *priceStore) version() string {
	st, err := os.Stat(ps.path)
	if err != nil {
		return "0"
	}
	return strconv.FormatInt(st.ModTime().UnixNano(), 10)
}

func validPrice(v float64) bool { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

func cleanModelPrices(f map[string]float64) map[string]float64 {
	out := map[string]float64{}
	for _, k := range priceFields {
		if v, ok := f[k]; ok && validPrice(v) {
			out[k] = v
		}
	}
	return out
}

func (ps *priceStore) save(p prices) error {
	if ps.path == "" {
		return errors.New("no config dir to store prices in")
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(ps.path), 0o755); err != nil {
		return err
	}
	tmp := ps.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, ps.path); err != nil {
		return err
	}
	// a write within the filesystem's mtime resolution must still bump the version
	now := time.Now()
	return os.Chtimes(ps.path, now, now)
}

func (s *server) getPrices(w http.ResponseWriter) {
	s.prices.mu.Lock()
	defer s.prices.mu.Unlock()
	p, saved, ver := s.prices.load()
	writeJSON(w, http.StatusOK, map[string]any{"cost": p.Cost, "mcost": p.MCost, "saved": saved, "ver": ver})
}

type priceChange struct {
	On    *bool    `json:"on"`
	Price *float64 `json:"price"`
}

// postPrices changes the prices. Body:
//
//	{"cost": {"in": {"price": 3}, "out": {"on": false}}}  — fields given are changed
//	{"mcost": {"model": {"in": 1.5, "out": null}, "other": null}}  — merged; null deletes
//	{"replace": true, "cost": …, "mcost": …}  — mcost replaced as a whole (the page)
//	{"reset": true}  — back to the defaults
func (s *server) postPrices(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Cost    map[string]priceChange         `json:"cost"`
		MCost   map[string]map[string]*float64 `json:"mcost"`
		Replace bool                           `json:"replace"`
		Reset   bool                           `json:"reset"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON body: " + err.Error()})
		return
	}
	s.prices.mu.Lock()
	defer s.prices.mu.Unlock()
	p, _, _ := s.prices.load()
	if body.Reset {
		p = defaultPrices()
	}
	for k, f := range body.Cost {
		cur, ok := p.Cost[k]
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unknown price field " + k + " (in, out, reason, cw, cr)"})
			return
		}
		if f.On != nil {
			cur.On = *f.On
		}
		if f.Price != nil {
			if !validPrice(*f.Price) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad price for " + k})
				return
			}
			cur.Price = *f.Price
		}
		p.Cost[k] = cur
	}
	if body.Replace && body.MCost != nil {
		p.MCost = map[string]map[string]float64{}
	}
	for m, f := range body.MCost {
		if f == nil {
			delete(p.MCost, m)
			continue
		}
		cur := p.MCost[m]
		if cur == nil {
			cur = map[string]float64{}
		}
		for k, v := range f {
			if _, ok := p.Cost[k]; !ok {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unknown price field " + k + " for model " + m})
				return
			}
			if v == nil {
				delete(cur, k)
			} else if !validPrice(*v) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad price " + k + " for model " + m})
				return
			} else {
				cur[k] = *v
			}
		}
		if len(cur) == 0 {
			delete(p.MCost, m)
		} else {
			p.MCost[m] = cur
		}
	}
	if err := s.prices.save(p); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cost": p.Cost, "mcost": p.MCost, "saved": true, "ver": s.prices.version()})
}
