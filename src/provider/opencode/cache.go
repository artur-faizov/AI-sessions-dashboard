package opencode

import (
	"sync"
	"time"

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
	settled   bool // every row was read settleMS after its last update
	calls     []provider.CallRec
	maxCtx    int64
	beats     []provider.Beat
	inflight  provider.Beat
	last      *msg
	lastParts []map[string]any
	rows      *rowCache
}

// settleMS is how long after its time_updated a row must have been read
// before its parsed copy is trusted. opencode stamps time_updated in whole
// milliseconds, so a second write within the millisecond of an earlier read
// leaves time_updated (and the session fingerprint) unchanged; the margin also
// covers clock skew between opencode and the dashboard (e.g. Windows vs WSL).
const settleMS = 2000

// rowCache memoizes parsed message/part rows by id and time_updated. Entries
// are never mutated after publication, so a recompute falls back to the
// previous generation's cache (prev) and promotes its hits. A row read
// within settleMS of its time_updated is parsed again next time.
type rowCache struct {
	msgs   map[string]rowT[msg]
	parts  map[string]rowT[part]
	prev   *rowCache
	now    int64 // when this generation's rows are read (unix ms)
	maxUpd int64 // the newest time_updated among the rows of this generation
}

type rowT[T any] struct {
	updated int64
	seen    int64 // when the row was read (unix ms)
	v       T
}

// settled reports whether the row was read long enough after its last
// update that a later write must carry a newer time_updated.
func (r rowT[T]) settled() bool { return r.seen-r.updated > settleMS }

func newRowCache(prev *rowCache, nowMS int64) *rowCache {
	return &rowCache{msgs: map[string]rowT[msg]{}, parts: map[string]rowT[part]{}, prev: prev, now: nowMS}
}

func (rc *rowCache) see(updated int64) {
	if updated > rc.maxUpd {
		rc.maxUpd = updated
	}
}

func (rc *rowCache) putMsg(id string, updated int64, m msg) {
	if rc != nil {
		rc.msgs[id] = rowT[msg]{updated, rc.now, m}
	}
}

func (rc *rowCache) putPart(id string, updated int64, p part) {
	if rc != nil {
		rc.parts[id] = rowT[part]{updated, rc.now, p}
	}
}

func (rc *rowCache) msg(id string, updated int64) (m msg, ok bool) {
	if rc == nil {
		return
	}
	rc.see(updated)
	if r, has := rc.msgs[id]; has && r.updated == updated && r.settled() {
		return r.v, true
	}
	if rc.prev != nil {
		if r, has := rc.prev.msgs[id]; has && r.updated == updated && r.settled() {
			rc.msgs[id] = r
			return r.v, true
		}
	}
	return
}

func (rc *rowCache) part(id string, updated int64) (p part, ok bool) {
	if rc == nil {
		return
	}
	rc.see(updated)
	if r, has := rc.parts[id]; has && r.updated == updated && r.settled() {
		return r.v, true
	}
	if rc.prev != nil {
		if r, has := rc.prev.parts[id]; has && r.updated == updated && r.settled() {
			rc.parts[id] = r
			return r.v, true
		}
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
	return f, ok && f.ver == ver && f.settled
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
	now := time.Now().UnixMilli()
	st.rows = newRowCache(prev.rows, now)
	f, err := sessionFacts(st, sid)
	st.rows = nil
	if err != nil {
		return sessFacts{}, err
	}
	f.rows.prev = nil // published cache must not retain older generations
	f.ver = ver
	// a row written in the millisecond just read could change again without
	// moving the fingerprint: recompute such a session until it settles
	f.settled = now-f.rows.maxUpd > settleMS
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
