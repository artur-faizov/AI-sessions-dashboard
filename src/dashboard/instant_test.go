package dashboard

import (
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
	nodes, err := s.mergedTreeInstant(nowMS, beatsFrom)
	if err != nil {
		t.Fatal(err)
	}
	return nodes
}

func waitSnapshot(t *testing.T, s *server, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.snapMu.Lock()
		snap := s.snap
		s.snapMu.Unlock()
		if snap != nil && len(snap.nodes) > 0 && snap.nodes[0].ID == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("background refresh did not publish the new snapshot")
}

func TestInstantServesSnapshotThenRefreshesInBackground(t *testing.T) {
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
	if nodes := snapNodes(t, s, now, from); len(nodes) != 1 || nodes[0].ID != "alpha:a" {
		t.Fatalf("stale request must still be served instantly from the snapshot: %+v", nodes)
	}
	waitSnapshot(t, s, "alpha:b")
	if nodes := snapNodes(t, s, now, from); len(nodes) != 1 || nodes[0].ID != "alpha:b" {
		t.Fatalf("after refresh: %+v", nodes)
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
	s.snapMu.Lock()
	busy := s.snapBusy
	s.snapMu.Unlock()
	if busy {
		t.Fatal("a fresh snapshot must not start a background rebuild")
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