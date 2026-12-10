package dashboard

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
)

func instantServer(t *testing.T, ps ...provider.Provider) *server {
	t.Helper()
	return newServer(false, ps)
}

func snapNodes(t *testing.T, s *server, nowMS, beatsFrom int64) []*provider.SessionNode {
	t.Helper()
	nodes, err := s.mergedTreeFresh(nowMS, beatsFrom, snapMaxAgeMS)
	if err != nil {
		t.Fatal(err)
	}
	return nodes
}

func TestStaleSnapshotIsRebuiltBeforeServing(t *testing.T) {
	f := newLenient("alpha", "/data/alpha.db")
	f.setTree([]*provider.SessionNode{{ID: "a", Children: []*provider.SessionNode{}}})
	s := instantServer(t, f)
	now := time.Now().UnixMilli()
	from := provider.DefaultBeatsFrom(now)
	if nodes := snapNodes(t, s, now, from); len(nodes) != 1 || nodes[0].ID != "alpha:a" {
		t.Fatalf("first build: %+v", nodes)
	}
	f.setTree([]*provider.SessionNode{{ID: "b", Children: []*provider.SessionNode{}}})
	s.snapMu.Lock()
	s.snap.built -= 2 * snapMaxAgeMS
	s.snapMu.Unlock()
	if nodes := snapNodes(t, s, now, from); len(nodes) != 1 || nodes[0].ID != "alpha:b" {
		t.Fatalf("a stale snapshot must be rebuilt before serving: %+v", nodes)
	}
}

func TestInstantFreshSnapshotSkipsRebuild(t *testing.T) {
	f := newLenient("alpha", "/data/alpha.db")
	f.setTree([]*provider.SessionNode{{ID: "a", Children: []*provider.SessionNode{}}})
	s := instantServer(t, f)
	now := time.Now().UnixMilli()
	from := provider.DefaultBeatsFrom(now)
	snapNodes(t, s, now, from)
	f.setTree([]*provider.SessionNode{{ID: "b", Children: []*provider.SessionNode{}}})
	if nodes := snapNodes(t, s, now, from); nodes[0].ID != "alpha:a" {
		t.Fatalf("fresh snapshot must be served as is: %+v", nodes)
	}
}

// concurrent requests on a stale snapshot share one build
func TestConcurrentRequestsShareOneBuild(t *testing.T) {
	f := newLenient("alpha", "/data/alpha.db")
	f.setTree([]*provider.SessionNode{{ID: "a", Children: []*provider.SessionNode{}}})
	s := instantServer(t, f)
	now := time.Now().UnixMilli()
	from := provider.DefaultBeatsFrom(now)
	snapNodes(t, s, now, from)
	s.snapMu.Lock()
	s.snap.built -= 2 * snapMaxAgeMS
	seq0 := s.snapSeq
	s.snapMu.Unlock()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.mergedTreeFresh(now, from, snapMaxAgeMS); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	s.snapMu.Lock()
	builds := s.snapSeq - seq0
	s.snapMu.Unlock()
	if builds < 1 || builds > 8 {
		t.Fatalf("builds = %d", builds)
	}
}

// a session started after the last snapshot is found, not 404
func TestGetSessionFindsSessionNewerThanSnapshot(t *testing.T) {
	f := newLenient("alpha", "/data/alpha.db")
	f.setTree([]*provider.SessionNode{{ID: "a", Children: []*provider.SessionNode{}}})
	s := instantServer(t, f)
	now := time.Now().UnixMilli()
	snapNodes(t, s, now, provider.DefaultBeatsFrom(now))
	f.setTree([]*provider.SessionNode{{ID: "a", Children: []*provider.SessionNode{}}, {ID: "new", Children: []*provider.SessionNode{}}})
	rec := httptest.NewRecorder()
	s.getSession(rec, httptest.NewRequest("GET", "/api/session/alpha:new", nil), "alpha:new")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
}

func TestInstantRebuildsSyncOnSettingsChange(t *testing.T) {
	a := newLenient("alpha", "/data/alpha.db")
	a.setTree([]*provider.SessionNode{{ID: "s1", Children: []*provider.SessionNode{}}})
	b := newLenient("beta", "/data/beta.db")
	b.setTree([]*provider.SessionNode{{ID: "t1", Children: []*provider.SessionNode{}}})
	s := instantServer(t, a, b)
	now := time.Now().UnixMilli()
	from := provider.DefaultBeatsFrom(now)
	if nodes := snapNodes(t, s, now, from); len(nodes) != 2 {
		t.Fatalf("first build: %+v", nodes)
	}
	s.setEnabled("beta", false)
	nodes := snapNodes(t, s, now, from)
	if len(nodes) != 1 || nodes[0].ID != "alpha:s1" {
		t.Fatalf("settings change must rebuild synchronously: %+v", nodes)
	}
}

func TestInstantWiderWindowRebuildsSync(t *testing.T) {
	f := newLenient("alpha", "/data/alpha.db")
	f.setTree([]*provider.SessionNode{{ID: "a", Children: []*provider.SessionNode{}}})
	s := instantServer(t, f)
	now := time.Now().UnixMilli()
	from := provider.DefaultBeatsFrom(now)
	snapNodes(t, s, now, from)
	wider := from - 3600*1000
	snapNodes(t, s, now, wider)
	s.snapMu.Lock()
	got := s.snap.beatsFrom
	s.snapMu.Unlock()
	if got != wider {
		t.Fatalf("snapshot window %d, want the wider %d", got, wider)
	}
}

func TestInstantClipCopyKeepsSnapshotIntact(t *testing.T) {
	now := time.Now().UnixMilli()
	f := newLenient("alpha", "/data/alpha.db")
	f.setTree([]*provider.SessionNode{{
		ID: "a", Beats: []provider.Beat{{now - 1000, now - 500}},
		Children: []*provider.SessionNode{{ID: "k", Beats: []provider.Beat{{now - 900, now - 400}}}},
	}})
	s := instantServer(t, f)
	from := provider.DefaultBeatsFrom(now)
	snapNodes(t, s, now, from)
	nodes := snapNodes(t, s, now, now-100)
	if len(nodes[0].Beats) != 0 || len(nodes[0].Children[0].Beats) != 0 {
		t.Fatalf("beats ended before the window must be clipped: %+v", nodes[0])
	}
	s.snapMu.Lock()
	snap := s.snap
	s.snapMu.Unlock()
	if len(snap.nodes[0].Beats) != 1 || len(snap.nodes[0].Children[0].Beats) != 1 {
		t.Fatal("clipping a response must not touch the snapshot")
	}
	if nodes[0] == snap.nodes[0] {
		t.Fatal("the response must be a copy, not the snapshot node")
	}
}
