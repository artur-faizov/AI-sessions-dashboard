package dashboard

import (
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// snapMaxAgeMS is how old a tree snapshot may get before a request kicks off
// a background rebuild; the request itself is always served from the snapshot.
const snapMaxAgeMS = 1000

// treeSnap is a built merged tree with qualified ids, kept for instant reuse.
// Its nodes and beat slices are never modified after publication.
type treeSnap struct {
	nodes     []*provider.SessionNode
	beatsFrom int64  // the window the snapshot's beats cover
	built     int64  // nowMS of the build
	gen       uint64 // settings generation the snapshot was built under
}

// bumpCfg invalidates the snapshot after a provider settings change, so the
// next request rebuilds synchronously instead of serving the old composition.
func (s *server) bumpCfg() {
	s.snapMu.Lock()
	s.cfgGen++
	s.snapMu.Unlock()
}

// mergedTreeInstant returns the merged tree immediately: a published snapshot
// is served as is (clipped to the requested beat window on a copy), while a
// stale one is rebuilt in the background for the next request. Only the very
// first build, a wider-than-cached beat window or a settings change waits for
// a synchronous build.
func (s *server) mergedTreeInstant(nowMS, beatsFrom int64) ([]*provider.SessionNode, error) {
	s.snapMu.Lock()
	snap := s.snap
	gen := s.cfgGen
	if snap != nil && snap.gen == gen && beatsFrom >= snap.beatsFrom {
		if nowMS-snap.built > snapMaxAgeMS && !s.snapBusy {
			s.snapBusy = true
			go s.refreshTree(gen, beatsFrom)
		}
		s.snapMu.Unlock()
		return clipTreeCopy(snap.nodes, beatsFrom), nil
	}
	s.snapMu.Unlock()
	from := snapBuildFrom(nowMS, beatsFrom)
	nodes, err := s.mergedTree(nowMS, from)
	if err != nil {
		return nil, err
	}
	s.snapMu.Lock()
	s.snap = &treeSnap{nodes: nodes, beatsFrom: from, built: time.Now().UnixMilli(), gen: gen}
	s.snapMu.Unlock()
	return clipTreeCopy(nodes, beatsFrom), nil
}

// snapBuildFrom widens the build window to the default 24h so one snapshot
// covers every beat window the UI asks for.
func snapBuildFrom(nowMS, beatsFrom int64) int64 {
	if def := provider.DefaultBeatsFrom(nowMS); def < beatsFrom {
		return def
	}
	return beatsFrom
}

// refreshTree rebuilds the snapshot in the background (one at a time). On
// error the previous snapshot stays and the next request retries.
func (s *server) refreshTree(gen uint64, beatsFrom int64) {
	now := time.Now().UnixMilli()
	from := snapBuildFrom(now, beatsFrom)
	nodes, err := s.mergedTree(now, from)
	s.snapMu.Lock()
	defer s.snapMu.Unlock()
	s.snapBusy = false
	if err == nil {
		s.snap = &treeSnap{nodes: nodes, beatsFrom: from, built: now, gen: gen}
	}
}

// warmTree builds the first snapshot in the background at startup so the
// first page load is served instantly too.
func (s *server) warmTree() {
	if len(s.available()) == 0 {
		return
	}
	now := time.Now().UnixMilli()
	s.mergedTreeInstant(now, provider.DefaultBeatsFrom(now))
}

// clipTreeCopy copies nodes with the beats ended before from dropped; the
// snapshot's own nodes and beat slices are never touched.
func clipTreeCopy(nodes []*provider.SessionNode, from int64) []*provider.SessionNode {
	if nodes == nil {
		return nil
	}
	out := make([]*provider.SessionNode, len(nodes))
	for i, n := range nodes {
		c := *n
		if n.Beats != nil {
			kept := make([]provider.Beat, 0, len(n.Beats))
			for _, b := range n.Beats {
				if b[1] == 0 || b[1] >= from || b[0] >= from {
					kept = append(kept, b)
				}
			}
			c.Beats = kept
		}
		c.Children = clipTreeCopy(n.Children, from)
		out[i] = &c
	}
	return out
}