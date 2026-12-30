package txn

import (
	"context"
	"strings"
	"time"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/storage"
)

// GCResult summarizes a garbage collection run.
type GCResult struct {
	RetainedSnapshots     int `json:"retained_snapshots"`
	RemovedChainSnapshots int `json:"removed_chain_snapshots"`
	RemovedOrphanSnapshot int `json:"removed_orphan_snapshots"`
	RemovedObjects        int `json:"removed_objects"`
	RemovedBlobs          int `json:"removed_blobs"`
	RemovedTrees          int `json:"removed_trees"`
}

func oldEnough(o storage.ObjectInfo, now time.Time, grace time.Duration) bool {
	if o.ModTime.IsZero() || grace <= 0 {
		return false
	}
	return now.Sub(o.ModTime) > grace
}

// GC removes unreferenced/orphan objects per the committed-chain retention
// rules. It holds the repo lease for the duration but does not bump generation.
func (m *Manager) GC(ctx context.Context, ref RepoRef, wait time.Duration) (GCResult, error) {
	t, err := m.BeginWrite(ctx, ref, "gc", wait)
	if err != nil {
		return GCResult{}, err
	}
	defer func() { _ = t.Abort(ctx) }()
	b := t.Backend()
	st := t.State()
	now := m.nowUTC()
	prefix := RepoPrefix(ref.Name)
	chain, err := m.WalkChain(ctx, b, ref.Name, st)
	if err != nil {
		return GCResult{}, err
	}
	retained := m.retained(chain)
	chainByPath := make(map[string]format.ChainEntry, len(chain))
	for _, e := range chain {
		chainByPath[e.Path] = e
	}
	res := GCResult{RetainedSnapshots: len(retained)}

	refObjects := map[string]bool{}
	refBlobs := map[string]bool{}
	refTrees := map[string]bool{}
	for _, e := range chain {
		if !retained[e.Path] {
			continue
		}
		for _, o := range e.Snap.Objects {
			refObjects[o.OID] = true
		}
		for _, bl := range e.Snap.Blobs {
			refBlobs[bl.OID] = true
		}
		for _, tree := range e.Snap.CommitTrees {
			refTrees[tree] = true
		}
	}

	snapObjs, err := storage.ListAll(ctx, b, prefix+"snapshots/")
	if err != nil {
		return res, err
	}
	for _, o := range snapObjs {
		rel := strings.TrimPrefix(o.Key, prefix)
		if _, onChain := chainByPath[rel]; onChain {
			if !retained[rel] {
				if err := b.Delete(ctx, o.Key); err != nil {
					return res, err
				}
				res.RemovedChainSnapshots++
			}
			continue
		}
		if oldEnough(o, now, m.gracePeriod) {
			if err := b.Delete(ctx, o.Key); err != nil {
				return res, err
			}
			res.RemovedOrphanSnapshot++
		}
	}

	sweep := func(subdir string, keep func(name string) bool, counter *int) error {
		objs, err := storage.ListAll(ctx, b, prefix+subdir)
		if err != nil {
			return err
		}
		for _, o := range objs {
			name := strings.TrimPrefix(o.Key, prefix+subdir)
			if keep(name) {
				continue
			}
			if oldEnough(o, now, m.gracePeriod) {
				if err := b.Delete(ctx, o.Key); err != nil {
					return err
				}
				*counter++
			}
		}
		return nil
	}
	if err := sweep("objects/", func(name string) bool { return refObjects[name] }, &res.RemovedObjects); err != nil {
		return res, err
	}
	if err := sweep("blobs/", func(name string) bool { return refBlobs[name] }, &res.RemovedBlobs); err != nil {
		return res, err
	}
	if err := sweep("trees/", func(name string) bool {
		if !strings.HasSuffix(name, ".json") {
			return false
		}
		return refTrees[strings.TrimSuffix(name, ".json")]
	}, &res.RemovedTrees); err != nil {
		return res, err
	}
	return res, nil
}
