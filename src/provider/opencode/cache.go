package opencode

import (
	"sync"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// sessVer fingerprints a session's stored rows cheaply: the row counts and
// the sums of their update times change whenever a message or part is
// inserted or updated, without reading any JSON.
type sessVer struct {
	msgs, msgUpd, parts, partUpd int64
}

// version reads the fingerprint of sid from the layout that serves it.
func (s *store) version(sid string) (sessVer, error) {
	var v sessVer
	v2, err := s.sessV2(sid)
	if err != nil {
		return v, err
	}
	mt, pt := "message", "part"
	if v2 {
		mt, pt = "session_message", "session_part"
	}
	if err := s.pool.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(time_updated), 0) FROM `+mt+` WHERE session_id = ?`, sid,
	).Scan(&v.msgs, &v.msgUpd); err != nil {
		return v, err
	}
	err = s.pool.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(time_updated), 0) FROM `+pt+` WHERE session_id = ?`, sid,
	).Scan(&v.parts, &v.partUpd)
	return v, err
}

// sessFacts is what the tree and /api/calls need from one session's history.
// The calls slice is shared with the cache and must not be modified.
type sessFacts struct {
	ver    sessVer
	calls  []provider.CallRec
	maxCtx int64
}

// callCache memoizes sessFacts per session across tree builds and call
// requests; an entry is reused while the session's stored rows are unchanged.
// A nil *callCache disables caching.
type callCache struct {
	mu sync.Mutex
	m  map[string]sessFacts
}

func (c *callCache) get(sid string, ver sessVer) (sessFacts, bool) {
	if c == nil {
		return sessFacts{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.m[sid]
	return f, ok && f.ver == ver
}

func (c *callCache) put(sid string, f sessFacts) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]sessFacts{}
	}
	c.m[sid] = f
}

func (c *callCache) clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m = nil
}

// prune drops the entries of sessions no longer in keep (archived, deleted).
func (c *callCache) prune(keep map[string]bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for sid := range c.m {
		if !keep[sid] {
			delete(c.m, sid)
		}
	}
}

// sessionFactsCached returns the session's calls and max context, recomputing
// them only when its stored rows changed since the last computation.
func sessionFactsCached(st *store, sid string, cc *callCache) (sessFacts, error) {
	ver, err := st.version(sid)
	if err != nil {
		return sessFacts{}, err
	}
	if f, ok := cc.get(sid, ver); ok {
		return f, nil
	}
	calls, maxCtx, err := sessionFacts(st, sid)
	if err != nil {
		return sessFacts{}, err
	}
	f := sessFacts{ver: ver, calls: calls, maxCtx: maxCtx}
	cc.put(sid, f)
	return f, nil
}