package txn

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/HinaChono/GitOL/internal/core/format"
)

// MetaPatch updates repository metadata (owner, description, default branch).
type MetaPatch struct {
	Owner         *string
	Description   *string
	DefaultBranch *string
}

// UpdateMeta applies a metadata write transaction (generation/snapshot unchanged).
func (m *Manager) UpdateMeta(ctx context.Context, ref RepoRef, patch MetaPatch, wait time.Duration) (*format.State, error) {
	tx, err := m.BeginWrite(ctx, ref, "meta", wait)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Abort(ctx) }()
	st := tx.State()
	if st == nil {
		return nil, ErrRepoNotFound
	}
	ns := *st
	if patch.Owner != nil {
		if err := format.ValidateOwner(*patch.Owner); err != nil {
			return nil, err
		}
		ns.Owner = *patch.Owner
	}
	if patch.Description != nil {
		if err := format.ValidateDescription(*patch.Description); err != nil {
			return nil, err
		}
		ns.Description = *patch.Description
	}
	if patch.DefaultBranch != nil {
		if err := format.ValidateDefaultBranch(*patch.DefaultBranch); err != nil {
			return nil, err
		}
		ns.DefaultBranch = *patch.DefaultBranch
	}
	ns.UpdatedAt = m.nowUTC()
	ns.Lock = nil
	if err := format.ValidateState(&ns); err != nil {
		return nil, err
	}
	if err := tx.CommitState(ctx, &ns); err != nil {
		return nil, err
	}
	return &ns, nil
}

// DeleteRef removes a branch or tag by committing a new snapshot (reason web).
func (m *Manager) DeleteRef(ctx context.Context, ref RepoRef, fullRef string, wait time.Duration) (*format.State, error) {
	if _, _, err := format.ParseRefShortName(fullRef); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRefNotFound, err)
	}
	tx, err := m.BeginWrite(ctx, ref, "web", wait)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Abort(ctx) }()
	st := tx.State()
	if st == nil || st.Snapshot == nil {
		return nil, ErrRefNotFound
	}
	snap, err := LoadSnapshot(ctx, tx.Backend(), ref.Name, *st.Snapshot)
	if err != nil {
		if errors.Is(err, ErrRepoCorrupt) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrRefNotFound, err)
	}
	if _, ok := snap.Refs[fullRef]; !ok {
		return nil, ErrRefNotFound
	}
	if fullRef == "refs/heads/"+st.DefaultBranch {
		return nil, ErrDefaultBranch
	}
	newRefs := make(map[string]string, len(snap.Refs))
	for k, v := range snap.Refs {
		if k != fullRef {
			newRefs[k] = v
		}
	}
	newCommitTrees := make(map[string]string, len(snap.CommitTrees))
	for k, v := range snap.CommitTrees {
		newCommitTrees[k] = v
	}
	newRefCommits := make(map[string]string, len(snap.RefCommits))
	for k, v := range snap.RefCommits {
		if k != fullRef {
			newRefCommits[k] = v
		}
	}
	ns := m.newSnapshotState(st, snap, newRefs, newRefCommits, newCommitTrees, format.ReasonWeb)
	snapPath, err := m.writeSnapshot(ctx, tx, ref.Name, &ns, st, newRefs, newRefCommits, newCommitTrees, snap.Objects, snap.Blobs, format.ReasonWeb)
	if err != nil {
		return nil, err
	}
	if err := tx.CommitState(ctx, &ns); err != nil {
		return nil, err
	}
	_ = snapPath
	return &ns, nil
}

// RestoreSnapshot restores a retained committed snapshot into a new generation.
func (m *Manager) RestoreSnapshot(ctx context.Context, ref RepoRef, targetGen int, wait time.Duration) (*format.State, error) {
	tx, err := m.BeginWrite(ctx, ref, "restore", wait)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Abort(ctx) }()
	st := tx.State()
	if st == nil || st.Snapshot == nil {
		return nil, ErrSnapshotNotFound
	}
	b := tx.Backend()
	chain, err := m.WalkChain(ctx, b, ref.Name, st)
	if err != nil {
		return nil, err
	}
	retained := m.retained(chain)
	var target *format.ChainEntry
	for i := range chain {
		if chain[i].Snap.Generation == targetGen {
			target = &chain[i]
			break
		}
	}
	if target == nil {
		return nil, ErrSnapshotNotFound
	}
	if !retained[target.Path] {
		return nil, ErrSnapshotNotRetained
	}
	newRefs := format.RefsFromList(target.Snap.Refs)
	newRefCommits := make(map[string]string, len(target.Snap.RefCommits))
	for k, v := range target.Snap.RefCommits {
		newRefCommits[k] = v
	}
	newCommitTrees := make(map[string]string, len(target.Snap.CommitTrees))
	for k, v := range target.Snap.CommitTrees {
		newCommitTrees[k] = v
	}
	ns := m.newSnapshotState(st, chain[0].Snap, newRefs, newRefCommits, newCommitTrees, format.ReasonRestore)
	if _, err := m.writeSnapshot(ctx, tx, ref.Name, &ns, st, newRefs, newRefCommits, newCommitTrees, target.Snap.Objects, target.Snap.Blobs, format.ReasonRestore); err != nil {
		return nil, err
	}
	if err := tx.CommitState(ctx, &ns); err != nil {
		return nil, err
	}
	return &ns, nil
}

func (m *Manager) newSnapshotState(st *format.State, old *format.Snapshot, refs, refCommits, commitTrees map[string]string, reason string) format.State {
	ns := *st
	ns.Lock = nil
	ns.Generation = st.Generation + 1
	ns.UpdatedAt = m.nowUTC()
	ns.Snapshot = nil // filled by writeSnapshot
	return ns
}

// writeSnapshot creates and uploads the new snapshot object, updates ns.Snapshot.
func (m *Manager) writeSnapshot(ctx context.Context, tx *Txn, name string, ns *format.State, old *format.State, refs, refCommits, commitTrees map[string]string, objects []format.ObjectRef, blobs []format.BlobRef, reason string) (string, error) {
	gen := old.Generation + 1
	path, err := format.NewSnapshotPath(gen)
	if err != nil {
		return "", err
	}
	snap := format.Snapshot{
		Schema: format.SchemaSnapshot, FormatVersion: format.FormatVersion,
		Generation: gen, Parent: old.Snapshot, CreatedAt: ns.UpdatedAt,
		Writer: m.instanceID, Reason: reason,
		Refs: refs, RefCommits: refCommits, CommitTrees: commitTrees,
		Objects: objects, Blobs: blobs,
	}
	if err := format.ValidateSnapshotObjectFormat(&snap, old.ObjectFormat); err != nil {
		return "", err
	}
	data, err := format.Marshal(snap)
	if err != nil {
		return "", err
	}
	if _, err := tx.PutBytes(ctx, SnapshotKey(name, path), data); err != nil {
		return "", err
	}
	ns.Snapshot = &path
	return path, nil
}
