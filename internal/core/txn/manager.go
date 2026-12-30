// Package txn implements GitOL cloud transactions: leases with fencing,
// repository creation/deletion, snapshot commits, ref updates, restore and
// garbage collection on top of storage.Backend.
package txn

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/storage"
)

var (
	ErrRepoNotFound        = errors.New("repository not found")
	ErrRepoExists          = errors.New("repository already exists")
	ErrRepoIncomplete      = errors.New("repository has incomplete creation residue")
	ErrRepoCorrupt         = errors.New("repository state is corrupt")
	ErrRepoBusy            = errors.New("repository is busy")
	ErrLeaseLost           = errors.New("write lease lost")
	ErrConflict            = errors.New("state conflict")
	ErrDefaultBranch       = errors.New("cannot delete the default branch")
	ErrRefNotFound         = errors.New("ref not found")
	ErrSnapshotNotFound    = errors.New("snapshot not found")
	ErrSnapshotNotRetained = errors.New("snapshot is no longer retained")
)

// Store provides cloud backends and the write gate (probe verification).
type Store interface {
	Backend(storageID string) (storage.Backend, error)
	EnsureWritable(ctx context.Context, storageID string) (storage.CoordMode, error)
}

// RepoRef identifies a repository copy on one storage connection.
type RepoRef struct {
	StorageID string
	Owner     string
	Name      string
}

// ManagerOptions configures a Manager. Zero values select defaults.
type ManagerOptions struct {
	Store         Store
	InstanceID    string
	Now           func() time.Time
	Sleep         func(ctx context.Context, d time.Duration) error
	LeaseTTL      time.Duration
	RenewEvery    time.Duration
	WaitLease     time.Duration
	PollInterval  time.Duration
	CreatePollMax time.Duration
	GracePeriod   time.Duration
	RetentionKeep int
	RetentionAge  time.Duration
}

// Manager coordinates cloud transactions.
type Manager struct {
	store         Store
	instanceID    string
	now           func() time.Time
	sleep         func(ctx context.Context, d time.Duration) error
	leaseTTL      time.Duration
	renewEvery    time.Duration
	waitLease     time.Duration
	pollInterval  time.Duration
	createPollMax time.Duration
	gracePeriod   time.Duration
	retentionKeep int
	retentionAge  time.Duration
}

func NewManager(opts ManagerOptions) *Manager {
	m := &Manager{
		store: opts.Store, instanceID: opts.InstanceID, now: opts.Now, sleep: opts.Sleep,
		leaseTTL: opts.LeaseTTL, renewEvery: opts.RenewEvery, waitLease: opts.WaitLease,
		pollInterval: opts.PollInterval, createPollMax: opts.CreatePollMax, gracePeriod: opts.GracePeriod,
		retentionKeep: opts.RetentionKeep, retentionAge: opts.RetentionAge,
	}
	if m.instanceID == "" {
		m.instanceID = "inst_unknown"
	}
	if m.now == nil {
		m.now = time.Now
	}
	if m.sleep == nil {
		m.sleep = sleepCtx
	}
	if m.leaseTTL <= 0 {
		m.leaseTTL = 60 * time.Second
	}
	if m.renewEvery <= 0 || m.renewEvery >= m.leaseTTL {
		m.renewEvery = m.leaseTTL / 3
	}
	if m.waitLease <= 0 {
		m.waitLease = 3 * time.Second
	}
	if m.pollInterval <= 0 {
		m.pollInterval = 100 * time.Millisecond
	}
	if m.createPollMax <= 0 {
		m.createPollMax = 2 * time.Second
	}
	if m.gracePeriod <= 0 {
		m.gracePeriod = 24 * time.Hour
	}
	if m.retentionKeep <= 0 {
		m.retentionKeep = format.KeepSnapshots
	}
	if m.retentionAge <= 0 {
		m.retentionAge = format.KeepFor
	}
	return m
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (m *Manager) nowUTC() time.Time { return m.now().UTC() }

// InstanceID returns the local instance identifier used in lock owners/writers.
func (m *Manager) InstanceID() string { return m.instanceID }

// RepoPrefix returns "repos/<name>/".
func RepoPrefix(name string) string { return format.RepoPrefix(name) }

// StateKey returns "repos/<name>/state.json".
func StateKey(name string) string { return format.StateKey(name) }

// SnapshotKey returns the full storage key for a snapshot relative path.
func SnapshotKey(name, rel string) string { return format.SnapshotKey(name, rel) }

// TreeKey returns "repos/<name>/trees/<treeOID>.json".
func TreeKey(name, treeOID string) string { return format.TreeKey(name, treeOID) }

// BlobKey returns "repos/<name>/blobs/<oid>".
func BlobKey(name, oid string) string { return format.BlobKey(name, oid) }

// ObjectKey returns "repos/<name>/objects/<oid>".
func ObjectKey(name, oid string) string { return format.ObjectKey(name, oid) }

// ReadState reads and validates state.json. It returns the ETag as well.
func ReadState(ctx context.Context, b storage.Backend, name string) (*format.State, string, error) {
	if err := format.ValidateRepoName(name); err != nil {
		return nil, "", ErrRepoNotFound
	}
	rc, info, err := b.Get(ctx, StateKey(name))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, "", ErrRepoNotFound
		}
		return nil, "", err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 1<<20+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > 1<<20 {
		return nil, "", fmt.Errorf("%w: state.json too large", ErrRepoCorrupt)
	}
	var st format.State
	if err := format.Unmarshal(data, &st); err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrRepoCorrupt, err)
	}
	if err := format.ValidateState(&st); err != nil {
		if errors.Is(err, format.ErrUnsupportedFormatVersion) {
			return nil, "", err
		}
		return nil, "", fmt.Errorf("%w: %v", ErrRepoCorrupt, err)
	}
	if st.Name != name {
		return nil, "", fmt.Errorf("%w: state name %q does not match directory %q", ErrRepoCorrupt, st.Name, name)
	}
	return &st, info.ETag, nil
}

// ReadStateBytes reads raw state.json bytes and ETag without validation.
func ReadStateBytes(ctx context.Context, b storage.Backend, name string) ([]byte, string, error) {
	rc, info, err := b.Get(ctx, StateKey(name))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, "", ErrRepoNotFound
		}
		return nil, "", err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 1<<20+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > 1<<20 {
		return nil, "", fmt.Errorf("%w: state.json too large", ErrRepoCorrupt)
	}
	return data, info.ETag, nil
}

// LoadSnapshot reads and validates a snapshot object.
func LoadSnapshot(ctx context.Context, b storage.Backend, name, rel string) (*format.Snapshot, error) {
	key := SnapshotKey(name, rel)
	rc, _, err := b.Get(ctx, key)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, storage.ErrNotFound
		}
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 16<<20+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 16<<20 {
		return nil, fmt.Errorf("snapshot %s too large", rel)
	}
	var snap format.Snapshot
	if err := format.Unmarshal(data, &snap); err != nil {
		return nil, fmt.Errorf("parse snapshot %s: %w", rel, err)
	}
	if err := format.ValidateSnapshot(&snap); err != nil {
		if errors.Is(err, format.ErrUnsupportedFormatVersion) {
			return nil, fmt.Errorf("%w: snapshot %s: %v", format.ErrUnsupportedFormatVersion, rel, err)
		}
		return nil, fmt.Errorf("invalid snapshot %s: %w", rel, err)
	}
	return &snap, nil
}

// LoadTreeIndex reads and validates trees/<treeOID>.json.
func LoadTreeIndex(ctx context.Context, b storage.Backend, name, treeOID string) (*format.TreeIndex, error) {
	if err := format.ValidateOID(treeOID); err != nil {
		return nil, fmt.Errorf("%w: tree oid: %v", ErrRepoCorrupt, err)
	}
	rc, _, err := b.Get(ctx, TreeKey(name, treeOID))
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 64<<20+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 64<<20 {
		return nil, fmt.Errorf("tree index %s too large", treeOID)
	}
	var idx format.TreeIndex
	if err := format.Unmarshal(data, &idx); err != nil {
		return nil, fmt.Errorf("parse tree index %s: %w", treeOID, err)
	}
	if err := format.ValidateTreeIndex(&idx); err != nil {
		return nil, fmt.Errorf("invalid tree index %s: %w", treeOID, err)
	}
	if idx.Tree != treeOID {
		return nil, fmt.Errorf("tree index %s has mismatched tree %s", treeOID, idx.Tree)
	}
	return &idx, nil
}

// WalkChain walks the committed snapshot chain from state.Snapshot.
func (m *Manager) WalkChain(ctx context.Context, b storage.Backend, name string, state *format.State) ([]format.ChainEntry, error) {
	if state == nil {
		return nil, fmt.Errorf("nil state")
	}
	chain, err := format.WalkChain(ctx, state, func(ctx context.Context, path string) (*format.Snapshot, error) {
		s, gerr := LoadSnapshot(ctx, b, name, path)
		if errors.Is(gerr, storage.ErrNotFound) {
			return nil, nil
		}
		return s, gerr
	})
	if err != nil {
		return nil, err
	}
	for _, e := range chain {
		if err := format.ValidateSnapshotObjectFormat(e.Snap, state.ObjectFormat); err != nil {
			return nil, fmt.Errorf("snapshot %s: %w", e.Path, err)
		}
	}
	return chain, nil
}

func (m *Manager) retained(chain []format.ChainEntry) map[string]bool {
	out := map[string]bool{}
	cutoff := m.nowUTC().Add(-m.retentionAge)
	for i, e := range chain {
		if i < m.retentionKeep || !e.Snap.CreatedAt.Before(cutoff) {
			out[e.Path] = true
		}
	}
	return out
}

// RetainedPaths returns retained snapshot paths for a chain.
func (m *Manager) RetainedPaths(chain []format.ChainEntry) map[string]bool { return m.retained(chain) }

// RetentionPolicy returns the configured snapshot retention policy.
func (m *Manager) RetentionPolicy() (keep int, age time.Duration) {
	return m.retentionKeep, m.retentionAge
}

// GracePeriod returns the orphan/object GC grace period.
func (m *Manager) GracePeriod() time.Duration { return m.gracePeriod }

func (m *Manager) newLockOwner() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return m.instanceID + "/" + hex.EncodeToString(b), nil
}

// retention-aware helper retained method used in gc.go.
func (m *Manager) retentionAgeDuration() time.Duration { return m.retentionAge }
