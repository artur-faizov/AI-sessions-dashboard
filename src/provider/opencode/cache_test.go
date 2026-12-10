package opencode

import (
	"testing"

	"github.com/artur-faizov/token-monitor/src/provider"
)

func TestCacheReusesFactsWhileRowsUnchanged(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	now := nowMS()
	seedSession(t, pool, "s1", now, nil, nil, nil, 1)
	// older than settleMS: a row this old is trusted while unchanged
	seedMsg(t, pool, "m1", "s1", now-10*settleMS, "assistant", true)
	p := activateDB(t, path)
	_, poolRO := p.poolFor()
	st, err := openStore(poolRO)
	if err != nil {
		t.Fatal(err)
	}
	f1, err := sessionFactsCached(st, "s1", &p.cache)
	if err != nil {
		t.Fatal(err)
	}
	f2, err := sessionFactsCached(st, "s1", &p.cache)
	if err != nil {
		t.Fatal(err)
	}
	if len(f1.calls) == 0 || &f1.calls[0] != &f2.calls[0] {
		t.Fatal("unchanged rows must reuse the cached calls slice")
	}
}

func TestCacheRefreshesWhenMessageChanges(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	now := nowMS()
	seedSession(t, pool, "s1", now, nil, nil, nil, 1)
	seedMsg(t, pool, "m1", "s1", now-1000, "assistant", true)
	p := activateDB(t, path)
	if n := flatten(mustTree(t, p))["s1"]; n.MaxCtx != 10 {
		t.Fatalf("maxctx %d, want 10", n.MaxCtx)
	}
	d := jdump(map[string]any{"role": "assistant",
		"tokens": map[string]any{"input": 500, "output": 5,
			"cache": map[string]any{"read": 0, "write": 0}, "reasoning": 0}})
	if _, err := pool.Exec(`UPDATE message SET data = ?, time_updated = time_updated + 1 WHERE id = 'm1'`, d); err != nil {
		t.Fatal(err)
	}
	if n := flatten(mustTree(t, p))["s1"]; n.MaxCtx != 500 {
		t.Fatalf("maxctx %d after update, want 500", n.MaxCtx)
	}
}

// opencode may rewrite a row within the millisecond the dashboard read it,
// leaving time_updated and the fingerprint unchanged: a recently updated row
// must not be trusted from the cache.
func TestCacheRereadsRowsUpdatedWithinSettle(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	now := nowMS()
	seedSession(t, pool, "s1", now, nil, nil, nil, 1)
	seedMsg(t, pool, "m1", "s1", now-1000, "assistant", true)
	p := activateDB(t, path)
	if n := flatten(mustTree(t, p))["s1"]; n.MaxCtx != 10 {
		t.Fatalf("maxctx %d, want 10", n.MaxCtx)
	}
	d := jdump(map[string]any{"role": "assistant",
		"tokens": map[string]any{"input": 500, "output": 5,
			"cache": map[string]any{"read": 0, "write": 0}, "reasoning": 0}})
	if _, err := pool.Exec(`UPDATE message SET data = ? WHERE id = 'm1'`, d); err != nil {
		t.Fatal(err)
	}
	if n := flatten(mustTree(t, p))["s1"]; n.MaxCtx != 500 {
		t.Fatalf("maxctx %d after a same-millisecond update, want 500", n.MaxCtx)
	}
}

func TestCacheRefreshesWhenPartChanges(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	now := nowMS()
	seedSession(t, pool, "s1", now, nil, nil, nil, 1)
	seedMsg(t, pool, "u1", "s1", now-2000, "user", false)
	seedMsg(t, pool, "a1", "s1", now-1000, "assistant", true)
	p := activateDB(t, path)
	calls, err := p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].Hu != provider.TrigNone {
		t.Fatalf("calls %+v, want one untriggered call", calls)
	}
	if _, err := pool.Exec(`INSERT INTO part VALUES (?,?,?,?,?,?)`,
		"p1", "u1", "s1", now-1900, now-1900, `{"type":"text","text":"hello"}`); err != nil {
		t.Fatal(err)
	}
	calls, err = p.SessionCalls("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].Hu != provider.TrigText {
		t.Fatalf("calls %+v after part insert, want a text-triggered call", calls)
	}
}

func TestCacheClearedOnPathSwitch(t *testing.T) {
	poolA, pathA := fixturePool(t)
	defer poolA.Close()
	now := nowMS()
	seedSession(t, poolA, "s1", now, nil, nil, nil, 1)
	seedMsg(t, poolA, "m1", "s1", now-1000, "assistant", true)
	poolB, pathB := fixturePool(t)
	defer poolB.Close()
	seedSession(t, poolB, "s2", now, nil, nil, nil, 1)
	p := activateDB(t, pathA)
	mustTree(t, p)
	if err := p.SetDataPath(pathB); err != nil {
		t.Fatal(err)
	}
	nodes := flatten(mustTree(t, p))
	if nodes["s1"] != nil || nodes["s2"] == nil {
		t.Fatalf("path switch must serve the new DB, got %v", keys(nodes))
	}
}

func TestCachePrunesVanishedSessions(t *testing.T) {
	pool, path := fixturePool(t)
	defer pool.Close()
	now := nowMS()
	seedSession(t, pool, "s1", now, nil, nil, nil, 1)
	seedSession(t, pool, "s2", now, nil, nil, nil, 1)
	p := activateDB(t, path)
	mustTree(t, p)
	if _, err := pool.Exec(`UPDATE session SET time_archived = ? WHERE id = 's2'`, now); err != nil {
		t.Fatal(err)
	}
	mustTree(t, p)
	p.cache.mu.Lock()
	_, kept := p.cache.m["s2"]
	p.cache.mu.Unlock()
	if kept {
		t.Fatal("archived session must be pruned from the cache")
	}
}

// TestBatchVersionsMatchPerSession checks the grouped fingerprint pass against
// the per-session queries across layouts, including a session present in both
// session and session_v2 whose legacy v1 rows must not leak into its v2
// fingerprint.
func TestBatchVersionsMatchPerSession(t *testing.T) {
	path := tempDBPath(t)
	pool := openRW(t, path)
	defer pool.Close()
	if _, err := pool.Exec(schemaV2); err != nil {
		t.Fatal(err)
	}
	now := nowMS()
	f := &v2fix{t: t, pool: pool}

	// v1-only session with a message and a part
	seedSession(t, pool, "v1s", now, nil, nil, nil, 1)
	seedMsg(t, pool, "v1m", "v1s", now-1000, "assistant", true)
	if _, err := pool.Exec(`INSERT INTO part VALUES (?,?,?,?,?,?)`,
		"v1p", "v1m", "v1s", now-900, now-900, `{"type":"text","text":"hi"}`); err != nil {
		t.Fatal(err)
	}

	// v2-only session with a message and a part
	f.session("v2s", "", now-2000, now)
	f.msg("v2m", "v2s", "assistant", now-1000, `{"time":{"created":1000},"tokens":{"input":1,"output":1,"cache":{"read":0,"write":0}}}`)
	f.part("v2m", "v2s", 0, "text", now-900, `{"type":"text","text":"hi"}`)

	// dual-layout session: legacy v1 rows plus current v2 rows
	seedSession(t, pool, "dual", now, nil, nil, nil, 1)
	seedMsg(t, pool, "dualv1m", "dual", now-3000, "assistant", true)
	if _, err := pool.Exec(`INSERT INTO part VALUES (?,?,?,?,?,?)`,
		"dualv1p", "dualv1m", "dual", now-2900, now-2900, `{"type":"text","text":"legacy"}`); err != nil {
		t.Fatal(err)
	}
	f.session("dual", "", now-2000, now)
	f.msg("dualv2m", "dual", "assistant", now-1000, `{"time":{"created":1000},"tokens":{"input":2,"output":2,"cache":{"read":0,"write":0}}}`)
	f.part("dualv2m", "dual", 0, "text", now-900, `{"type":"text","text":"current"}`)

	st, err := openStore(pool)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := st.batchVersions()
	if err != nil {
		t.Fatal(err)
	}
	for _, sid := range []string{"v1s", "v2s", "dual"} {
		per, err := st.version(sid)
		if err != nil {
			t.Fatal(err)
		}
		if batch[sid] != per {
			t.Fatalf("%s: batch %+v != per-session %+v", sid, batch[sid], per)
		}
	}
	// the dual session must fingerprint its v2 rows only (1 message, 1 part)
	if d := batch["dual"]; d.msgs != 1 || d.parts != 1 {
		t.Fatalf("dual fingerprint %+v, want v2-only 1 message / 1 part", d)
	}
}
