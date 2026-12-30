package txn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/storage"
)

// Txn is an active write transaction holding a cloud lease (CAS or WebDAV LOCK).
type Txn struct {
	m       *Manager
	backend storage.Backend
	ref     RepoRef
	mode    storage.CoordMode
	purpose string
	owner   string

	mu        sync.Mutex
	state     *format.State
	etag      string
	lockToken string
	lost      bool
	finished  bool
	cancel    context.CancelFunc
	wg        sync.WaitGroup
}

// BeginWrite verifies the storage write gate and acquires a lease.
// wait < 0 uses the manager's default wait; wait == 0 fails immediately if busy.
func (m *Manager) BeginWrite(ctx context.Context, ref RepoRef, purpose string, wait time.Duration) (*Txn, error) {
	if err := format.ValidateRepoName(ref.Name); err != nil {
		return nil, ErrRepoNotFound
	}
	mode, err := m.store.EnsureWritable(ctx, ref.StorageID)
	if err != nil {
		return nil, err
	}
	b, err := m.store.Backend(ref.StorageID)
	if err != nil {
		return nil, err
	}
	owner, err := m.newLockOwner()
	if err != nil {
		return nil, err
	}
	t := &Txn{m: m, backend: b, ref: ref, mode: mode, purpose: purpose, owner: owner}
	waitDur := wait
	if waitDur < 0 {
		waitDur = m.waitLease
	}
	switch mode {
	case storage.ModeCAS:
		err = t.acquireCAS(ctx, waitDur)
	case storage.ModeServerLock:
		err = t.acquireServerLock(ctx, waitDur)
	case storage.ModeSingleWriter:
		err = t.acquireSingle(ctx)
	default:
		err = fmt.Errorf("unsupported coordination mode %q", mode)
	}
	if err != nil {
		return nil, err
	}
	t.startHeartbeat()
	return t, nil
}

func (t *Txn) acquireCAS(ctx context.Context, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		st, etag, err := ReadState(ctx, t.backend, t.ref.Name)
		if err != nil {
			return err
		}
		if st.Lock != nil && t.m.nowUTC().Before(st.Lock.ExpiresAt) {
			if !time.Now().Before(deadline) {
				return ErrRepoBusy
			}
			d := t.m.pollInterval
			if rem := time.Until(deadline); rem < d {
				d = rem
			}
			if err := t.m.sleep(ctx, d); err != nil {
				return err
			}
			continue
		}
		now := t.m.nowUTC()
		ns := *st
		ns.Lock = &format.Lock{Owner: t.owner, Purpose: t.purpose, AcquiredAt: now, ExpiresAt: now.Add(t.m.leaseTTL)}
		ns.UpdatedAt = now
		data, err := format.Marshal(ns)
		if err != nil {
			return err
		}
		info, err := putBytes(ctx, t.backend, StateKey(t.ref.Name), data, &storage.Precondition{IfMatch: etag})
		if err == nil {
			if info.ETag == "" {
				si, serr := t.backend.Stat(ctx, StateKey(t.ref.Name))
				if serr != nil {
					return serr
				}
				info.ETag = si.ETag
			}
			if info.ETag == "" {
				return fmt.Errorf("storage backend did not return an ETag for state.json")
			}
			t.state = &ns
			t.etag = info.ETag
			return nil
		}
		if errors.Is(err, storage.ErrPreconditionFailed) {
			if !time.Now().Before(deadline) {
				return ErrConflict
			}
			continue
		}
		return err
	}
}

func (t *Txn) acquireServerLock(ctx context.Context, wait time.Duration) error {
	locker, ok := t.backend.(storage.Locker)
	if !ok {
		return fmt.Errorf("server-lock mode selected but backend does not implement locking")
	}
	key := StateKey(t.ref.Name)
	deadline := time.Now().Add(wait)
	for {
		token, err := locker.Lock(ctx, key, t.m.leaseTTL)
		if err == nil {
			st, etag, rerr := ReadState(ctx, t.backend, t.ref.Name)
			if rerr != nil {
				_ = locker.Unlock(context.Background(), key, token)
				return rerr
			}
			t.state = st
			t.etag = etag
			t.lockToken = token
			return nil
		}
		if !errors.Is(err, storage.ErrLocked) {
			return err
		}
		if !time.Now().Before(deadline) {
			return ErrRepoBusy
		}
		d := t.m.pollInterval
		if rem := time.Until(deadline); rem < d {
			d = rem
		}
		if err := t.m.sleep(ctx, d); err != nil {
			return err
		}
	}
}

func (t *Txn) acquireSingle(ctx context.Context) error {
	st, etag, err := ReadState(ctx, t.backend, t.ref.Name)
	if err != nil {
		return err
	}
	t.state = st
	t.etag = etag
	return nil
}

func (t *Txn) startHeartbeat() {
	if t.mode == storage.ModeSingleWriter || t.m.renewEvery <= 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		ticker := time.NewTicker(t.m.renewEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				rctx, rc := context.WithTimeout(context.Background(), t.m.renewEvery)
				_ = t.renewInternal(rctx)
				rc()
			}
		}
	}()
}

func (t *Txn) stopHeartbeat() {
	t.mu.Lock()
	cancel := t.cancel
	t.cancel = nil
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	t.wg.Wait()
}

// Renew extends the lease. It is also called periodically by the heartbeat.
func (t *Txn) Renew(ctx context.Context) error {
	return t.renewInternal(ctx)
}

func (t *Txn) renewInternal(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return nil
	}
	if t.lost {
		return ErrLeaseLost
	}
	now := t.m.nowUTC()
	switch t.mode {
	case storage.ModeCAS:
		if t.state == nil || t.state.Lock == nil {
			t.lost = true
			return ErrLeaseLost
		}
		ns := *t.state
		nl := *ns.Lock
		nl.ExpiresAt = now.Add(t.m.leaseTTL)
		ns.Lock = &nl
		ns.UpdatedAt = now
		data, err := format.Marshal(ns)
		if err != nil {
			return err
		}
		info, err := putBytes(ctx, t.backend, StateKey(t.ref.Name), data, &storage.Precondition{IfMatch: t.etag})
		if err != nil {
			if errors.Is(err, storage.ErrPreconditionFailed) {
				t.lost = true
				return ErrLeaseLost
			}
			return err
		}
		if info.ETag == "" {
			si, serr := t.backend.Stat(ctx, StateKey(t.ref.Name))
			if serr != nil {
				return serr
			}
			info.ETag = si.ETag
		}
		if info.ETag == "" {
			return fmt.Errorf("storage backend did not return an ETag for state.json")
		}
		t.state = &ns
		t.etag = info.ETag
	case storage.ModeServerLock:
		locker, ok := t.backend.(storage.Locker)
		if !ok {
			t.lost = true
			return ErrLeaseLost
		}
		if err := locker.RefreshLock(ctx, StateKey(t.ref.Name), t.lockToken, t.m.leaseTTL); err != nil {
			t.lost = true
			return ErrLeaseLost
		}
	}
	return nil
}

// CommitState atomically commits newState (lock must be nil), releasing the lease.
func (t *Txn) CommitState(ctx context.Context, newState *format.State) error {
	t.stopHeartbeat()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return errors.New("transaction already finished")
	}
	if t.lost {
		return ErrLeaseLost
	}
	if newState == nil {
		return errors.New("nil state")
	}
	if err := format.ValidateState(newState); err != nil {
		return err
	}
	if newState.Name != t.ref.Name {
		return fmt.Errorf("state name %q does not match repo %q", newState.Name, t.ref.Name)
	}
	if newState.Lock != nil {
		return errors.New("commit state must clear lock")
	}
	ns := *newState
	data, err := format.Marshal(ns)
	if err != nil {
		return err
	}
	key := StateKey(t.ref.Name)
	renewedAt := t.m.nowUTC()
	if ns.UpdatedAt.IsZero() {
		ns.UpdatedAt = renewedAt
		data, _ = format.Marshal(ns)
	}
	switch t.mode {
	case storage.ModeCAS:
		info, err := putBytes(ctx, t.backend, key, data, &storage.Precondition{IfMatch: t.etag})
		if err != nil {
			if errors.Is(err, storage.ErrPreconditionFailed) {
				t.lost = true
				return ErrConflict
			}
			return err
		}
		t.etag = info.ETag
	case storage.ModeServerLock:
		info, err := t.backend.Put(ctx, key, bytes.NewReader(data), int64(len(data)), &storage.Precondition{LockToken: t.lockToken})
		if err != nil {
			if errors.Is(err, storage.ErrLocked) || errors.Is(err, storage.ErrPreconditionFailed) {
				t.lost = true
				return ErrLeaseLost
			}
			return err
		}
		t.etag = info.ETag
		if locker, ok := t.backend.(storage.Locker); ok {
			_ = locker.Unlock(ctx, key, t.lockToken)
		}
	case storage.ModeSingleWriter:
		info, err := putBytes(ctx, t.backend, key, data, nil)
		if err != nil {
			return err
		}
		t.etag = info.ETag
	default:
		return fmt.Errorf("unsupported coordination mode %q", t.mode)
	}
	t.state = &ns
	t.finished = true
	t.lockToken = ""
	return nil
}

// Abort releases the lease (best effort, fresh background context when the
// caller's context is already canceled). It is a no-op after commit.
func (t *Txn) Abort(ctx context.Context) error {
	t.stopHeartbeat()
	t.mu.Lock()
	if t.finished {
		t.mu.Unlock()
		return nil
	}
	t.finished = true
	mode := t.mode
	state := t.state
	etag := t.etag
	token := t.lockToken
	t.mu.Unlock()
	if ctx == nil || ctx.Err() != nil {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ctx = c
	}
	key := StateKey(t.ref.Name)
	switch mode {
	case storage.ModeCAS:
		if state == nil || state.Lock == nil {
			return nil
		}
		ns := *state
		ns.Lock = nil
		ns.UpdatedAt = t.m.nowUTC()
		data, err := format.Marshal(ns)
		if err != nil {
			return err
		}
		_, err = putBytes(ctx, t.backend, key, data, &storage.Precondition{IfMatch: etag})
		if err != nil && !errors.Is(err, storage.ErrPreconditionFailed) && !errors.Is(err, storage.ErrNotFound) {
			return err
		}
	case storage.ModeServerLock:
		if locker, ok := t.backend.(storage.Locker); ok {
			if err := locker.Unlock(ctx, key, token); err != nil && !errors.Is(err, storage.ErrLocked) && !errors.Is(err, storage.ErrNotFound) {
				return err
			}
		}
	}
	return nil
}

// State returns the transaction's current state (do not mutate).
func (t *Txn) State() *format.State {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state == nil {
		return nil
	}
	cp := *t.state
	return &cp
}

// ETag returns the current state ETag.
func (t *Txn) ETag() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.etag
}

// Mode returns the coordination mode in use.
func (t *Txn) Mode() storage.CoordMode { return t.mode }

// Backend returns the underlying storage backend.
func (t *Txn) Backend() storage.Backend { return t.backend }

// Lost reports whether the lease has been lost.
func (t *Txn) Lost() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lost
}

// PutObject uploads an immutable object (no preconditions) while holding the lease.
func (t *Txn) PutObject(ctx context.Context, key string, r io.Reader, size int64) (storage.ObjectInfo, error) {
	return t.backend.Put(ctx, key, r, size, nil)
}

// PutBytes uploads an immutable byte object while holding the lease.
func (t *Txn) PutBytes(ctx context.Context, key string, data []byte) (storage.ObjectInfo, error) {
	return putBytes(ctx, t.backend, key, data, nil)
}

func putBytes(ctx context.Context, b storage.Backend, key string, data []byte, pre *storage.Precondition) (storage.ObjectInfo, error) {
	return b.Put(ctx, key, bytes.NewReader(data), int64(len(data)), pre)
}

// SnapshotWrite describes the content to commit as a new immutable snapshot.
type SnapshotWrite struct {
	Refs        map[string]string
	RefCommits  map[string]string
	CommitTrees map[string]string
	Objects     []format.ObjectRef
	Blobs       []format.BlobRef
	Reason      string
	CreatedAt   time.Time
	Writer      string
}

// CommitSnapshot commits desired content as the next generation on the cloud
// copy, optionally updating metadata in the same state commit. If the current
// snapshot already has identical content and metadata matches, it returns the
// existing state without writing anything.
func (m *Manager) CommitSnapshot(ctx context.Context, ref RepoRef, w SnapshotWrite, patch MetaPatch, wait time.Duration) (*format.State, bool, error) {
	tx, err := m.BeginWrite(ctx, ref, w.Reason, wait)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Abort(ctx) }()
	st := tx.State()
	if st == nil {
		return nil, false, ErrRepoNotFound
	}
	// Detect no-op using the current snapshot.
	var cur *format.Snapshot
	if st.Snapshot != nil {
		cur, err = LoadSnapshot(ctx, tx.Backend(), ref.Name, *st.Snapshot)
		if err != nil {
			return nil, false, err
		}
	}
	ns := *st
	metaChanged := false
	if patch.Owner != nil && *patch.Owner != ns.Owner {
		if err := format.ValidateOwner(*patch.Owner); err != nil {
			return nil, false, err
		}
		ns.Owner = *patch.Owner
		metaChanged = true
	}
	if patch.Description != nil && *patch.Description != ns.Description {
		if err := format.ValidateDescription(*patch.Description); err != nil {
			return nil, false, err
		}
		ns.Description = *patch.Description
		metaChanged = true
	}
	if patch.DefaultBranch != nil && *patch.DefaultBranch != ns.DefaultBranch {
		if err := format.ValidateDefaultBranch(*patch.DefaultBranch); err != nil {
			return nil, false, err
		}
		ns.DefaultBranch = *patch.DefaultBranch
		metaChanged = true
	}
	contentSame := cur != nil && format.SnapshotRefsEqual(cur.Refs, w.Refs)
	if contentSame && !metaChanged {
		return st, false, nil
	}
	if cur == nil && len(w.Refs) == 0 && !metaChanged {
		return st, false, nil
	}
	// Empty repositories do not create a snapshot unless refs exist and changed.
	if !contentSame && (len(w.Refs) > 0 || (cur != nil && len(cur.Refs) > 0)) {
		gen := st.Generation + 1
		path, err := format.NewSnapshotPath(gen)
		if err != nil {
			return nil, false, err
		}
		created := w.CreatedAt.UTC().Truncate(time.Second)
		if created.IsZero() {
			created = m.nowUTC()
		}
		writer := w.Writer
		if writer == "" {
			writer = m.instanceID
		}
		reason := w.Reason
		if reason == "" {
			reason = format.ReasonWeb
		}
		snap := format.Snapshot{
			Schema: format.SchemaSnapshot, FormatVersion: format.FormatVersion,
			Generation: gen, Parent: st.Snapshot, CreatedAt: created, Writer: writer, Reason: reason,
			Refs: format.RefsFromList(w.Refs), RefCommits: cloneMap(w.RefCommits), CommitTrees: cloneMap(w.CommitTrees),
			Objects: append([]format.ObjectRef(nil), w.Objects...), Blobs: append([]format.BlobRef(nil), w.Blobs...),
		}
		if err := format.ValidateSnapshotObjectFormat(&snap, st.ObjectFormat); err != nil {
			return nil, false, err
		}
		data, err := format.Marshal(snap)
		if err != nil {
			return nil, false, err
		}
		if _, err := tx.PutBytes(ctx, SnapshotKey(ref.Name, path), data); err != nil {
			return nil, false, err
		}
		ns.Generation = gen
		ns.Snapshot = &path
	}
	ns.Lock = nil
	ns.UpdatedAt = m.nowUTC()
	if err := format.ValidateState(&ns); err != nil {
		return nil, false, err
	}
	if err := tx.CommitState(ctx, &ns); err != nil {
		return nil, false, err
	}
	return &ns, true, nil
}

func cloneMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
