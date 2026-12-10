package dashboard

import (
	"time"

	"github.com/artur-faizov/token-monitor/src/provider"
)

// snapMaxAgeMS is how old a tree snapshot may be and still be served; an
// older one is rebuilt before the request is answered, so a response is never
// more than this behind the data on disk.
const snapMaxAgeMS = 1000

// treeSnap is a built merged tree with qualified ids, kept for reuse by
// requests that arrive within snapMaxAgeMS. Its nodes and beat slices are
// never modified after publication.
type treeSnap struct {
	nodes     []*provider.SessionNode
	beatsFrom int64  // the window the snapshot's beats cover
	built     int64  // nowMS of the build
	gen       uint64 // settings generation the snapshot was built under
	seq       uint64 // build number, to tell a waiter its build has landed
}

// bumpCfg invalidates the snapshot after a provider settings change, so the
// next request rebuilds instead of serving the old composition.
func (s *server) bumpCfg() {
	s.snapMu.Lock()
	s.cfgGen++
	s.snapMu.Unlock()
}

// mergedTreeFresh returns the merged tree as of at most maxAgeMS ago: a recent
// enough snapshot is reused (clipped to the requested beat window on a copy),
// otherwise the tree is rebuilt before returning (maxAgeMS < 0 always
// rebuilds). Concurrent requests share one build: a request that finds a
// build running waits for it and takes its result.
func (s *server) mergedTreeFresh(nowMS, beatsFrom, maxAgeMS int64) ([]*provider.SessionNode, error) {
	var waited uint64 // seq of the last build this request waited for, 0 for none
	for {
		s.snapMu.Lock()
		snap, gen := s.snap, s.cfgGen
		if snap != nil && snap.gen == gen && beatsFrom >= snap.beatsFrom &&
			(maxAgeMS >= 0 && nowMS-snap.built <= maxAgeMS || waited != 0 && snap.seq >= waited) {
			s.snapMu.Unlock()
			return clipTreeCopy(snap.nodes, beatsFrom), nil
		}
		if wait := s.snapWait; wait != nil {
			// take the running build's result; if it fails or does not fit
			// (window, settings), the next round builds again
			waited = s.snapSeq
			s.snapMu.Unlock()
			<-wait
			continue
		}
		s.snapSeq++
		seq := s.snapSeq
		done := make(chan struct{})
		s.snapWait = done
		s.snapMu.Unlock()

		built := time.Now().UnixMilli()
		from := snapBuildFrom(built, beatsFrom)
		nodes, err := s.mergedTree(built, from)

		s.snapMu.Lock()
		s.snapWait = nil
		if err == nil {
			s.snap = &treeSnap{nodes: nodes, beatsFrom: from, built: built, gen: gen, seq: seq}
		}
		s.snapMu.Unlock()
		close(done)
		if err != nil {
			return nil, err
		}
		return clipTreeCopy(nodes, beatsFrom), nil
	}
}

// snapBuildFrom widens the build window to the default 24h so one snapshot
// covers every beat window the UI asks for.
func snapBuildFrom(nowMS, beatsFrom int64) int64 {
	return min(provider.DefaultBeatsFrom(nowMS), beatsFrom)
}

// warmTree builds the first snapshot at startup, so a page opened right away
// shares that build instead of starting its own.
func (s *server) warmTree() {
	if len(s.available()) == 0 {
		return
	}
	now := time.Now().UnixMilli()
	s.mergedTreeFresh(now, provider.DefaultBeatsFrom(now), snapMaxAgeMS)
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
