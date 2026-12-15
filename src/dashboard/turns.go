package dashboard

import (
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// Turn is one exchange of the /api/turns payload: a call triggered by the
// human (Hu set) and every call after it up to the next such call — the
// human's message, the AI's work in between and what it came back with. A
// session whose first call is not human-triggered (a subagent) still starts
// its first exchange there. First and Last index the session's calls
// (0-based, as in /api/calls); Start is when the first call started, Dur the
// wall time from then to the end of the last call, CtxIn the first
// call's context (when the human's message reached the AI), Ctx the last
// call's context (at the end of the exchange). You is one line of the first call's trigger parts, AI one line of
// the last call's reply (see turnText).
type Turn struct {
	K        int           `json:"k"`
	First    int           `json:"first"`
	Last     int           `json:"last"`
	FirstMid string        `json:"first_mid"`
	LastMid  string        `json:"last_mid"`
	N        int           `json:"n"`
	Hu       provider.Trig `json:"hu"`
	Ask      bool          `json:"ask,omitempty"`
	Start    int64         `json:"start"`
	Dur      int64         `json:"dur"`
	CtxIn    int64         `json:"ctx_in"`
	Ctx      int64         `json:"ctx"`
	You      string        `json:"you"`
	AI       string        `json:"ai"`
}

// turnTextMax is the length (in runes) of the one-line texts of a Turn.
const turnTextMax = 300

// buildTurns splits calls into exchanges (texts left empty, mids not
// qualified).
func buildTurns(calls []provider.CallRec) []Turn {
	turns := []Turn{}
	for i, c := range calls {
		if len(turns) == 0 || c.Hu != provider.TrigNone {
			turns = append(turns, Turn{K: len(turns) + 1, First: i, FirstMid: c.Mid, Hu: c.Hu})
		}
		t := &turns[len(turns)-1]
		t.Last, t.LastMid, t.N = i, c.Mid, i-t.First+1
		t.Ask = t.Ask || c.Ask
	}
	for i := range turns {
		t := &turns[i]
		a, b := calls[t.First], calls[t.Last]
		t.Start = provider.CallStart(a)
		t.Dur = max(0, provider.CallEnd(b)-t.Start)
		t.CtxIn, t.Ctx = a.Ctx, b.Ctx
	}
	return turns
}

// turnText is one line of the first readable part: a text part's text, a
// tool part's output, else its input, else its name; whitespace collapsed,
// cut to turnTextMax runes. Empty when no part has any text.
func turnText(parts []any) string {
	for _, p := range parts {
		kind, txt := partText(p)
		if kind != "text" && kind != "tool" {
			continue
		}
		if s := strings.Join(strings.Fields(txt), " "); s != "" {
			if r := []rune(s); len(r) > turnTextMax {
				s = string(r[:turnTextMax])
			}
			return s
		}
	}
	return ""
}

// partText returns a trigger part's kind and the text turnText reads from
// it. Providers build parts as TriggerPartText/TriggerPartTool; the folder
// provider decodes them from JSON into maps.
func partText(p any) (string, string) {
	first := func(vs ...any) string {
		for _, v := range vs {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
		return ""
	}
	switch x := p.(type) {
	case provider.TriggerPartText:
		return x.Kind, x.Text
	case *provider.TriggerPartText:
		return x.Kind, x.Text
	case provider.TriggerPartTool:
		return x.Kind, first(x.Output, x.Input, x.Tool)
	case *provider.TriggerPartTool:
		return x.Kind, first(x.Output, x.Input, x.Tool)
	case map[string]any:
		k, _ := x["kind"].(string)
		if k == "text" {
			return k, first(x["text"])
		}
		return k, first(x["output"], x["input"], x["tool"])
	}
	b, err := json.Marshal(p)
	if err != nil {
		return "", ""
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return "", ""
	}
	return partText(m)
}

// triggerBatcher is implemented by providers that resolve the triggers of
// many calls of one session at once (CallTrigger may scan every session).
type triggerBatcher interface {
	SessionTriggers(sid string, calls []provider.CallRec) (map[string]*provider.TriggerResp, error)
}

// turnTextCache keeps the one-line texts of finished calls by qualified mid
// and the provider's data path: what preceded a call and what a finished call
// replied never change within one snapshot, so a live session polled every few
// seconds only re-reads its unfinished last call (a settled one is cached too,
// see provider.SettledProvider). The data path keeps snapshots apart: another
// export folder or DB under the same ids is read anew, not served from here.
type turnTextCache struct {
	mu sync.Mutex
	m  map[string]string
}

// turnTextCacheMax bounds the cache; it is dropped whole when full.
const turnTextCacheMax = 50000

func (c *turnTextCache) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[key]
	return v, ok
}

func (c *turnTextCache) put(key, v string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) >= turnTextCacheMax {
		c.m = map[string]string{}
	}
	c.m[key] = v
}

// turnFlight is one /api/turns computation; requests for the same session
// that arrive while it runs wait for it and share its result.
type turnFlight struct {
	done  chan struct{}
	turns []Turn
	err   error
	dups  int // requests that joined it (guarded by turnFlights.mu); only read by tests
}

// turnFlights runs at most one computation per session at a time
// (singleflight keyed by provider and session id): a slow provider polled
// every 2 s must not start a full lookup per poll.
type turnFlights struct {
	mu sync.Mutex
	m  map[string]*turnFlight
}

func (g *turnFlights) do(key string, fn func() ([]Turn, error)) ([]Turn, error) {
	g.mu.Lock()
	if f, ok := g.m[key]; ok {
		f.dups++
		g.mu.Unlock()
		<-f.done
		return f.turns, f.err
	}
	if g.m == nil {
		g.m = map[string]*turnFlight{}
	}
	f := &turnFlight{done: make(chan struct{}), err: errors.New("turns computation failed")}
	g.m[key] = f
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.m, key)
		g.mu.Unlock()
		close(f.done)
	}()
	f.turns, f.err = fn()
	return f.turns, f.err
}

// turns returns the exchanges of session sid of provider p (see
// sessionTurns); concurrent requests for one session share one computation.
func (s *server) turns(p provider.Provider, sid string) ([]Turn, error) {
	return s.turnFlights.do(qualify(p.Name(), sid), func() ([]Turn, error) {
		calls, err := p.SessionCalls(sid)
		if err != nil {
			return nil, err
		}
		return s.sessionTurns(p, sid, calls)
	})
}

// turnKey is the turnTextCache key of the "you" or "ai" text of call mid.
// path is the provider's current data path: it scopes the text to the snapshot
// it was read from, so switching the export folder (or DB) under the same
// provider name and message ids never serves the previous source's texts.
func turnKey(kind, name, path, mid string) string {
	return kind + "\x00" + qualify(name, mid) + "\x00" + path
}

// sessionTurns returns the exchanges of session sid of provider p, calls
// being its SessionCalls, with qualified mids and their texts. Texts of
// finished calls come from the cache; the session's last call may still be
// running, so its texts are read anew and never cached, unless the provider
// reports it settled (provider.SettledProvider). A text is cached as soon as
// its call's trigger is read, and only when the provider found one; a call
// whose per-call lookup fails is logged and keeps empty texts. A failed
// batched SessionTriggers is a session-level error and is returned.
func (s *server) sessionTurns(p provider.Provider, sid string, calls []provider.CallRec) ([]Turn, error) {
	turns := buildTurns(calls)
	if len(turns) == 0 {
		return turns, nil
	}
	name := p.Name()
	path := p.DataPath()
	last := calls[len(calls)-1]
	live := last.Mid
	if sp, ok := p.(provider.SettledProvider); ok && sp.CallSettled(last) {
		live = ""
	}

	// texts by cache key: the cached ones now, the others as they are read
	texts := map[string]string{}
	type wantT struct{ you, ai bool }
	need := map[string]*wantT{}
	var needCalls []provider.CallRec
	want := func(i int, kind string) {
		mid := calls[i].Mid
		key := turnKey(kind, name, path, mid)
		if mid != live {
			if v, ok := s.turnTexts.get(key); ok {
				texts[key] = v
				return
			}
		}
		w := need[mid]
		if w == nil {
			w = &wantT{}
			need[mid] = w
			needCalls = append(needCalls, calls[i])
		}
		if kind == "you" {
			w.you = true
		} else {
			w.ai = true
		}
	}
	for _, t := range turns {
		want(t.First, "you")
		want(t.Last, "ai")
	}

	// record sets the wanted texts of mid from its trigger r (nil when not
	// found or failed: empty, not cached).
	record := func(mid string, r *provider.TriggerResp) {
		w := need[mid]
		set := func(kind string, parts []any) {
			key := turnKey(kind, name, path, mid)
			v := turnText(parts)
			texts[key] = v
			if r != nil && mid != live {
				s.turnTexts.put(key, v)
			}
		}
		var parts, reply []any
		if r != nil {
			parts, reply = r.Parts, r.Reply
		}
		if w.you {
			set("you", parts)
		}
		if w.ai {
			set("ai", reply)
		}
	}
	if len(needCalls) > 0 {
		if b, ok := p.(triggerBatcher); ok {
			// a failed batch is a session-level failure (session gone, store
			// down): per-call lookups would fail the same way at N times the
			// cost, so report it; the page keeps the texts it already shows.
			// A batcher skips the calls it cannot resolve on its own.
			m, err := b.SessionTriggers(sid, needCalls)
			if err != nil {
				return nil, err
			}
			for _, c := range needCalls {
				record(c.Mid, m[c.Mid])
			}
		} else {
			for _, c := range needCalls {
				r, err := p.CallTrigger(c.Mid)
				if err != nil {
					log.Printf("turns: %s trigger of %s: %v", name, c.Mid, err)
					r = nil
				}
				record(c.Mid, r)
			}
		}
	}

	for i := range turns {
		t := &turns[i]
		t.You = texts[turnKey("you", name, path, t.FirstMid)]
		t.AI = texts[turnKey("ai", name, path, t.LastMid)]
		t.FirstMid, t.LastMid = qualify(name, t.FirstMid), qualify(name, t.LastMid)
	}
	return turns, nil
}
