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
	seedMsg(t, pool, "m1", "s1", now-1000, "assistant", true)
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