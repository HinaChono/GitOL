package format

import (
	"context"
	"fmt"
	"time"
)

const (
	KeepSnapshots = 100
	KeepFor       = 7 * 24 * time.Hour
)

// ChainEntry is one committed snapshot on the chain, newest first.
type ChainEntry struct {
	Path string
	Snap *Snapshot
}

// WalkChain walks the committed snapshot chain starting at state.Snapshot.
// get returns (nil, nil) when a snapshot object is missing; the chain stops
// there (older objects become unreachable orphans). Any read error aborts.
func WalkChain(ctx context.Context, state *State, get func(ctx context.Context, path string) (*Snapshot, error)) ([]ChainEntry, error) {
	if state == nil || state.Snapshot == nil {
		return []ChainEntry{}, nil
	}
	path := *state.Snapshot
	expectedGen := state.Generation
	if expectedGen < 1 {
		return nil, fmt.Errorf("state generation %d has snapshot %q", expectedGen, path)
	}
	var chain []ChainEntry
	for {
		gen, err := ParseSnapshotPath(path)
		if err != nil {
			return nil, err
		}
		if gen != expectedGen {
			return nil, fmt.Errorf("snapshot chain generation mismatch: path generation %d, expected %d", gen, expectedGen)
		}
		snap, err := get(ctx, path)
		if err != nil {
			return nil, err
		}
		if snap == nil {
			break
		}
		if err := ValidateSnapshot(snap); err != nil {
			return nil, fmt.Errorf("snapshot %s: %w", path, err)
		}
		if snap.Generation != expectedGen {
			return nil, fmt.Errorf("snapshot %s generation %d, expected %d", path, snap.Generation, expectedGen)
		}
		chain = append(chain, ChainEntry{Path: path, Snap: snap})
		if snap.Parent == nil {
			break
		}
		parentGen, err := ParseSnapshotPath(*snap.Parent)
		if err != nil {
			return nil, err
		}
		if parentGen != snap.Generation-1 {
			return nil, fmt.Errorf("snapshot %s parent generation %d is not %d", path, parentGen, snap.Generation-1)
		}
		path = *snap.Parent
		expectedGen = parentGen
	}
	return chain, nil
}

// IndexByGeneration maps generation numbers to chain entries.
func IndexByGeneration(chain []ChainEntry) map[int]ChainEntry {
	out := make(map[int]ChainEntry, len(chain))
	for _, e := range chain {
		out[e.Snap.Generation] = e
	}
	return out
}

// Retained returns paths of chain snapshots kept by the v1 retention policy:
// all snapshots younger than KeepFor (7 days) plus the latest KeepSnapshots (100).
func Retained(chain []ChainEntry, now time.Time) map[string]bool {
	out := map[string]bool{}
	cutoff := now.Add(-KeepFor)
	for i, e := range chain {
		if i < KeepSnapshots || !e.Snap.CreatedAt.Before(cutoff) {
			out[e.Path] = true
		}
	}
	return out
}
