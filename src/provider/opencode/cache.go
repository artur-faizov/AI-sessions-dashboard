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
// The calls slice is shared with the cache and must not be modified. beats
// holds the completed calls of the whole history (inflight, when non-zero,
// is the trailing unfinished one); last/lastParts feed the live state. rows
// keeps the parsed message/part JSON so a later recompute parses only the
// rows whose time_updated changed.
type sessFacts struct {
	ver       sessVer
	calls     []provider.CallRec
	maxCtx    int64
	beats     []provider.Beat
	inflight  provider.Beat
	last      *msg
	lastParts []map[string]any
	rows      *rowCache
}

// rowCache memoizes parsed message/part rows by id and time_updated. Entries
// are never mutated after publication, so a recompute falls back to the
// previous generation's cache (prev) and promotes its hits.
type rowCache struct {
	msgs  map[string]rowT[msg]
	parts map[string]rowT[part]
	prev  *rowCache
}

type rowT[T any] struct {
	updated int64
	v       T
}

func newRowCache(prev *rowCache) *rowCache {
	return &rowCache{msgs: map[string]rowT[msg]{}, parts: map[string]rowT[part]{}, prev: prev}
}

func (rc *rowCache) msg(id string, updated int64) (m msg, ok bool) {
	if rc == nil {
		return
	}
	if r, has := rc.msgs[id]; has && r.updated == updated {
		return r.v, true
	}
	if m, ok = rc.prev.msg(id, updated); ok {
		rc.msgs[id] = rowT[msg]{updated, m}
	}
	return
}

func (rc *rowCache) part(id string, updated int64) (p part, ok bool) {
	if rc == nil {
		return
	}
	if r, has := rc.parts[id]; has && r.updated == updated {
		return r.v, true
	}
	if p, ok = rc.prev.part(id, updated); ok {
		rc.parts[id] = rowT[part]{updated, p}
	}
	return
}

// msgAny returns the cached message regardless of its update time, for
// fields that never change after creation (the role).
func (rc *rowCache) msgAny(id string) (msg, bool) {
	if rc == nil {
		return msg{}, false
	}
	if r, ok := rc.msgs[id]; ok {
		return r.v, true
	}
	return rc.prev.msgAny(id)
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

// getAny returns the last entry of sid regardless of its version, so a
// recompute can reuse the parsed rows that did not change.
func (c *callCache) getAny(sid string) (sessFacts, bool) {
	if c == nil {
		return sessFacts{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.m[sid]
	return f, ok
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
// them only when its stored rows changed since the last computation; unchanged
// rows keep their parsed JSON across recomputes. When the store carries batch
// fingerprints (vers), the per-session fingerprint queries are skipped.
func sessionFactsCached(st *store, sid string, cc *callCache) (sessFacts, error) {
	ver := st.vers[sid] // absent (empty session) => zero fingerprint
	if st.vers == nil {
		var err error
		if ver, err = st.version(sid); err != nil {
			return sessFacts{}, err
		}
	}
	if f, ok := cc.get(sid, ver); ok {
		return f, nil
	}
	prev, _ := cc.getAny(sid)
	st.rows = newRowCache(prev.rows)
	f, err := sessionFacts(st, sid)
	st.rows = nil
	if err != nil {
		return sessFacts{}, err
	}
	f.rows.prev = nil // published cache must not retain older generations
	f.ver = ver
	cc.put(sid, f)
	return f, nil
}

// batchVersions fingerprints every session with one grouped pass per table
// instead of two queries per session. A session present in session_v2 uses the
// v2 tables (matching sessV2); the rest use v1, so legacy v1 rows of a migrated
// session are not mixed in. Sessions with no rows fingerprint to zero.
func (s *store) batchVersions() (map[string]sessVer, error) {
	out := map[string]sessVer{}
	v2set := map[string]bool{}
	if s.v2 {
		rows, err := s.pool.Query(`SELECT id FROM session_v2`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			v2set[id] = true
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	add := func(tbl string, msgs, v2 bool) error {
		rows, err := s.pool.Query(`SELECT session_id, COUNT(*), COALESCE(SUM(time_updated),0) FROM ` + tbl + ` GROUP BY session_id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var sid string
			var c, sum int64
			if err := rows.Scan(&sid, &c, &sum); err != nil {
				return err
			}
			if v2set[sid] != v2 {
				continue
			}
			v := out[sid]
			if msgs {
				v.msgs, v.msgUpd = c, sum
			} else {
				v.parts, v.partUpd = c, sum
			}
			out[sid] = v
		}
		return rows.Err()
	}
	for _, t := range s.sessionTables() {
		v2 := t == "session_v2"
		mt, pt := "message", "part"
		if v2 {
			mt, pt = "session_message", "session_part"
		}
		if err := add(mt, true, v2); err != nil {
			return nil, err
		}
		if err := add(pt, false, v2); err != nil {
			return nil, err
		}
	}
	return out, nil
}
