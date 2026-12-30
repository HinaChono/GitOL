package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HinaChono/GitOL/internal/core/cache"
	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/core/repo"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/txn"
	"github.com/HinaChono/GitOL/internal/instance"
)

const localRepoSchema = "gitol.local.repo.v2"

var (
	ErrLastConnection          = errors.New("cannot remove the last cloud connection")
	ErrConnectionNotFound      = errors.New("cloud connection not attached to repository")
	ErrStorageAlreadyConnected = errors.New("storage connection already attached to repository")
	ErrRepoNameConflict        = errors.New("a repository with this owner/name already exists")
)

// LocalRepoMeta is the canonical local metadata for one logical repository.
// It is independent of any single cloud copy; copies share RepoID.
type LocalRepoMeta struct {
	Schema        string    `json:"schema"`
	RepoID        string    `json:"repo_id"`
	Owner         string    `json:"owner"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	DefaultBranch string    `json:"default_branch"`
	ObjectFormat  string    `json:"object_format"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	Connections   []string  `json:"connections"`
}

func (m *LocalRepoMeta) copy() *LocalRepoMeta {
	if m == nil {
		return nil
	}
	cp := *m
	cp.Connections = append([]string(nil), m.Connections...)
	return &cp
}

func (m *LocalRepoMeta) hasConnection(id string) bool {
	for _, c := range m.Connections {
		if c == id {
			return true
		}
	}
	return false
}

// RepoManager owns the logical repository registry, durable local working Git
// repositories, per-cloud upload queues and their background worker.
type RepoManager struct {
	sm         *StorageManager
	txn        *txn.Manager
	git        *gitx.Runner
	paths      instance.Paths
	cache      *cache.Layout
	now        func() time.Time
	log        logLike
	instanceID string
	hooksDir   string

	mu    sync.RWMutex
	metas map[string]*LocalRepoMeta

	opMuMu sync.Mutex
	opMu   map[string]*sync.Mutex

	queueMuMu sync.Mutex
	queueMu   map[string]*sync.Mutex

	worker *QueueWorker
	event  func(repoID, storageID, action string)
}

type logLike interface {
	Info(msg string, args ...any)
	Warn(msg string, args ...any)
	Error(msg string, args ...any)
}

// NewRepoManager creates the repo manager. Call Init before use.
func NewRepoManager(sm *StorageManager, txm *txn.Manager, git *gitx.Runner, paths instance.Paths, cacheLayout *cache.Layout, instanceID, hooksDir string, now func() time.Time, logger logLike, event func(repoID, storageID, action string)) *RepoManager {
	if now == nil {
		now = time.Now
	}
	return &RepoManager{
		sm: sm, txn: txm, git: git, paths: paths, cache: cacheLayout, instanceID: instanceID, hooksDir: hooksDir,
		now: now, log: logger, event: event, metas: map[string]*LocalRepoMeta{},
		opMu: map[string]*sync.Mutex{}, queueMu: map[string]*sync.Mutex{},
	}
}

func (m *RepoManager) Init(ctx context.Context) error {
	for _, d := range []string{m.paths.ReposDir, m.paths.QueueDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(m.paths.ReposDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		meta, err := m.readMetaFile(filepath.Join(m.paths.ReposDir, e.Name(), "meta.json"))
		if err != nil {
			m.log.Warn("skip invalid local repo metadata", "id", e.Name(), "err", err)
			continue
		}
		m.metas[meta.RepoID] = meta
	}
	if m.worker == nil {
		m.worker = newQueueWorker(m)
	}
	if ctx != nil {
		m.RepairQueues(ctx)
	}
	return nil
}

func (m *RepoManager) Start(ctx context.Context) {
	if m.worker != nil {
		m.worker.Start(ctx)
	}
}

func (m *RepoManager) Close() {
	if m.worker != nil {
		m.worker.Close()
	}
}

func (m *RepoManager) QueueWorker() *QueueWorker { return m.worker }

func (m *RepoManager) metaPath(repoID string) string {
	return filepath.Join(m.paths.ReposDir, repoID, "meta.json")
}

func (m *RepoManager) gitDir(repoID string) string {
	return filepath.Join(m.paths.ReposDir, repoID, "repo.git")
}

func (m *RepoManager) readMetaFile(path string) (*LocalRepoMeta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var meta LocalRepoMeta
	if err := format.Unmarshal(data, &meta); err != nil {
		return nil, err
	}
	if err := validateLocalMeta(&meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

func validateLocalMeta(meta *LocalRepoMeta) error {
	if meta == nil {
		return fmt.Errorf("meta is nil")
	}
	if meta.Schema != localRepoSchema {
		return fmt.Errorf("local meta schema %q is invalid", meta.Schema)
	}
	if err := format.ValidateRepoID(meta.RepoID); err != nil {
		return err
	}
	if err := format.ValidateOwner(meta.Owner); err != nil {
		return err
	}
	if err := format.ValidateRepoName(meta.Name); err != nil {
		return err
	}
	if err := format.ValidateDescription(meta.Description); err != nil {
		return err
	}
	if err := format.ValidateDefaultBranch(meta.DefaultBranch); err != nil {
		return err
	}
	if !format.ValidObjectFormat(meta.ObjectFormat) {
		return fmt.Errorf("invalid object format %q", meta.ObjectFormat)
	}
	if meta.CreatedAt.IsZero() || meta.UpdatedAt.IsZero() {
		return fmt.Errorf("timestamps must not be zero")
	}
	seen := map[string]bool{}
	for _, sid := range meta.Connections {
		if err := format.ValidateStorageID(sid); err != nil {
			return err
		}
		if seen[sid] {
			return fmt.Errorf("duplicate connection %q", sid)
		}
		seen[sid] = true
	}
	return nil
}

func (m *RepoManager) saveMetaLocked(meta *LocalRepoMeta) error {
	sort.Strings(meta.Connections)
	if err := validateLocalMeta(meta); err != nil {
		return err
	}
	if err := writeJSONAtomic(m.metaPath(meta.RepoID), meta, 0o600); err != nil {
		return err
	}
	m.mu.Lock()
	m.metas[meta.RepoID] = meta.copy()
	m.mu.Unlock()
	return nil
}

func (m *RepoManager) opLock(repoID string) *sync.Mutex {
	m.opMuMu.Lock()
	defer m.opMuMu.Unlock()
	mu := m.opMu[repoID]
	if mu == nil {
		mu = &sync.Mutex{}
		m.opMu[repoID] = mu
	}
	return mu
}

func (m *RepoManager) LockRepo(repoID string) func() {
	mu := m.opLock(repoID)
	mu.Lock()
	return mu.Unlock
}

func (m *RepoManager) metaCopy(repoID string) (*LocalRepoMeta, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	meta, ok := m.metas[repoID]
	if !ok {
		return nil, false
	}
	return meta.copy(), true
}

func (m *RepoManager) listRepoIDs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.metas))
	for id := range m.metas {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (m *RepoManager) metasSorted() []*LocalRepoMeta {
	m.mu.RLock()
	out := make([]*LocalRepoMeta, 0, len(m.metas))
	for _, meta := range m.metas {
		out = append(out, meta.copy())
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Owner != out[j].Owner {
			return out[i].Owner < out[j].Owner
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].RepoID < out[j].RepoID
	})
	return out
}

// Resolve maps the Git/Web identity owner/name to one logical repository.
func (m *RepoManager) Resolve(ctx context.Context, owner, name string) (*LocalRepoMeta, error) {
	if err := format.ValidateOwner(owner); err != nil {
		return nil, ErrRepoNotFound
	}
	if err := format.ValidateRepoName(name); err != nil {
		return nil, ErrRepoNotFound
	}
	var found []*LocalRepoMeta
	for _, meta := range m.metasSorted() {
		if meta.Owner == owner && meta.Name == name {
			found = append(found, meta)
		}
	}
	if len(found) == 1 {
		return found[0], nil
	}
	if len(found) > 1 {
		return nil, ErrRepoAmbiguous
	}
	// One discovery attempt on miss so repositories written by another instance
	// become visible; do not block indefinitely on unreachable storages.
	dctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_ = m.DiscoverAll(dctx)
	for _, meta := range m.metasSorted() {
		if meta.Owner == owner && meta.Name == name {
			found = append(found, meta)
		}
	}
	switch len(found) {
	case 0:
		return nil, ErrRepoNotFound
	case 1:
		return found[0], nil
	default:
		return nil, ErrRepoAmbiguous
	}
}

func (m *RepoManager) Get(ctx context.Context, repoID string) (*LocalRepoMeta, error) {
	if meta, ok := m.metaCopy(repoID); ok {
		return meta, nil
	}
	_ = ctx
	return nil, ErrRepoNotFound
}

func (m *RepoManager) emitRepoEvent(repoID, storageID, action string) {
	if m.event != nil {
		m.event(repoID, storageID, action)
	}
}

// DiscoverAll scans configured storages for valid v2 repository copies and
// merges them into the local logical registry.
func (m *RepoManager) DiscoverAll(ctx context.Context) error {
	var firstErr error
	for _, e := range m.sm.storageEntriesSorted() {
		sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := m.DiscoverStorage(sctx, e.id)
		cancel()
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// DiscoverStorage scans one storage connection for repository copies.
func (m *RepoManager) DiscoverStorage(ctx context.Context, storageID string) error {
	b, err := m.sm.Backend(storageID)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	if dl, ok := b.(storage.DirLister); ok {
		entries, derr := dl.ListDir(ctx, "repos")
		if derr != nil {
			return derr
		}
		for _, e := range entries {
			if e.IsDir && format.ValidateRepoName(e.Name) == nil {
				names[e.Name] = true
			}
		}
	} else {
		objs, lerr := storage.ListAll(ctx, b, "repos/")
		if lerr != nil {
			return lerr
		}
		for _, o := range objs {
			rest := strings.TrimPrefix(o.Key, "repos/")
			if rest == "" {
				continue
			}
			name := rest
			if i := strings.IndexByte(rest, '/'); i >= 0 {
				name = rest[:i]
			}
			if format.ValidateRepoName(name) == nil {
				names[name] = true
			}
		}
	}
	var firstErr error
	for name := range names {
		st, _, rerr := txn.ReadState(ctx, b, name)
		if rerr != nil {
			continue
		}
		m.mu.RLock()
		existing := m.metas[st.RepoID]
		m.mu.RUnlock()
		if existing != nil {
			if !existing.hasConnection(storageID) && existing.Name == st.Name {
				mu := m.opLock(st.RepoID)
				mu.Lock()
				// Re-read under lock to avoid clobbering concurrent edits.
				cur, ok := m.metaCopy(st.RepoID)
				if ok && !cur.hasConnection(storageID) && cur.Name == st.Name {
					cur.Connections = append(cur.Connections, storageID)
					cur.UpdatedAt = m.now().UTC()
					if serr := m.saveMetaLocked(cur); serr != nil && firstErr == nil {
						firstErr = serr
					}
				}
				mu.Unlock()
			}
			continue
		}
		meta := &LocalRepoMeta{
			Schema: localRepoSchema, RepoID: st.RepoID, Owner: st.Owner, Name: st.Name,
			Description: st.Description, DefaultBranch: st.DefaultBranch, ObjectFormat: st.ObjectFormat,
			CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt, Connections: []string{storageID},
		}
		if err := validateLocalMeta(meta); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := writeJSONAtomic(m.metaPath(meta.RepoID), meta, 0o600); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		m.mu.Lock()
		if _, ok := m.metas[meta.RepoID]; !ok {
			m.metas[meta.RepoID] = meta
		}
		m.mu.Unlock()
	}
	return firstErr
}

// RepairQueues reconciles durable local working repositories with queue state
// after a restart or crash. Interrupted pushes are re-enqueued from Git objects
// already accepted locally; missing queues are baselined safely.
func (m *RepoManager) RepairQueues(ctx context.Context) {
	for _, repoID := range m.listRepoIDs() {
		unlock := m.LockRepo(repoID)
		meta, ok := m.metaCopy(repoID)
		if !ok {
			unlock()
			continue
		}
		gitDir := m.gitDir(repoID)
		if !gitx.IsValidMirror(ctx, m.git, gitDir) {
			unlock()
			continue
		}
		qmu := m.queueLock(repoID)
		qmu.Lock()
		q, err := m.loadQueueLocked(repoID)
		if err != nil {
			qmu.Unlock()
			unlock()
			continue
		}
		if q.Desired == nil {
			desired, derr := m.buildDesiredForMeta(ctx, meta, format.ReasonPush)
			if derr != nil {
				qmu.Unlock()
				unlock()
				continue
			}
			desired.Revision = 1
			// Safety: never replace a non-empty cloud snapshot with an empty local mirror.
			cloudHasContent := false
			if len(desired.Refs) == 0 {
				for _, sid := range meta.Connections {
					b, berr := m.sm.Backend(sid)
					if berr != nil {
						continue
					}
					if st, _, rerr := txn.ReadState(ctx, b, meta.Name); rerr == nil && st.Snapshot != nil {
						cloudHasContent = true
						break
					}
				}
			}
			safe := len(desired.Refs) > 0 || !cloudHasContent
			if safe {
				q.Desired = desired
				now := m.now().UTC()
				files := allDesiredFiles(desired)
				for _, sid := range meta.Connections {
					t := q.target(sid)
					matches := false
					if b, berr := m.sm.Backend(sid); berr == nil {
						if st, _, rerr := txn.ReadState(ctx, b, meta.Name); rerr == nil {
							t.CommittedGeneration = st.Generation
							if st.Owner == meta.Owner && st.Description == meta.Description && st.DefaultBranch == meta.DefaultBranch {
								if desiredRefsMatchCloud(ctx, b, meta.Name, st, desired.Refs) {
									matches = true
								}
							}
						}
					}
					t.Status = "idle"
					t.DesiredRevision = desired.Revision
					t.UpdatedAt = now
					t.LastSyncedAt = &now
					t.Pending = nil
					if !matches {
						t.Status = "queued"
						t.DesiredRevision = 0
						t.LastSyncedAt = nil
						for _, qf := range files {
							t.Pending = append(t.Pending, qf)
						}
						sort.Slice(t.Pending, func(i, j int) bool { return t.Pending[i].key() < t.Pending[j].key() })
					}
				}
				if serr := m.saveRevisionFileLocked(repoID, desired); serr == nil {
					_ = m.saveQueueLocked(q)
					m.notifyQueue(repoID, "")
				}
			}
			qmu.Unlock()
			unlock()
			continue
		}
		prev := q.Desired
		qmu.Unlock()
		if prev != nil {
			cur, derr := m.buildDesiredForMeta(ctx, meta, format.ReasonPush)
			if derr == nil {
				changed := !format.SnapshotRefsEqual(cur.Refs, prev.Refs) ||
					cur.Owner != prev.Owner || cur.Description != prev.Description || cur.DefaultBranch != prev.DefaultBranch
				if changed {
					_ = m.enqueueLocalChangeLocked(ctx, meta, format.ReasonPush, "")
				}
			}
		}
		unlock()
	}
}

func desiredRefsMatchCloud(ctx context.Context, b storage.Backend, name string, st *format.State, refs map[string]string) bool {
	if st.Snapshot == nil {
		return len(refs) == 0
	}
	snap, err := txn.LoadSnapshot(ctx, b, name, *st.Snapshot)
	if err != nil {
		return false
	}
	return format.SnapshotRefsEqual(snap.Refs, refs)
}

// ensureLocalGitLocked makes sure the durable local working repository exists.
// If missing it materializes it from the first readable cloud copy. Caller
// holds the repo operation lock.
func (m *RepoManager) ensureLocalGitLocked(ctx context.Context, meta *LocalRepoMeta) (string, error) {
	gitDir := m.gitDir(meta.RepoID)
	if gitx.IsValidMirror(ctx, m.git, gitDir) {
		return gitDir, nil
	}
	var lastErr error
	for _, sid := range meta.Connections {
		b, err := m.sm.Backend(sid)
		if err != nil {
			lastErr = err
			continue
		}
		st, _, rerr := txn.ReadState(ctx, b, meta.Name)
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if st.RepoID != meta.RepoID {
			lastErr = fmt.Errorf("storage %s repo_id mismatch", sid)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(gitDir), 0o700); err != nil {
			return "", err
		}
		if err := repo.MaterializeMirror(ctx, m.git, m.hooksDir, gitDir, b, meta.Name, st); err != nil {
			lastErr = fmt.Errorf("materialize from %s: %w", sid, err)
			continue
		}
		return gitDir, nil
	}
	if lastErr == nil {
		lastErr = ErrRepoNotFound
	}
	return "", fmt.Errorf("local working repository is unavailable: %w", lastErr)
}

func (m *RepoManager) EnsureLocalGit(ctx context.Context, meta *LocalRepoMeta) (string, error) {
	unlock := m.LockRepo(meta.RepoID)
	defer unlock()
	return m.ensureLocalGitLocked(ctx, meta)
}

// CreateRepo creates a logical repository with cloud copies on every selected
// storage. All cloud state creations are rolled back if any target fails.
func (m *RepoManager) CreateRepo(ctx context.Context, p createRepoRequest, defaultOwner string) (*LocalRepoMeta, error) {
	if err := format.ValidateOwner(p.Owner); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStorageConfigInvalid, err)
	}
	if err := format.ValidateRepoName(p.Name); err != nil {
		return nil, err
	}
	if err := format.ValidateDescription(p.Description); err != nil {
		return nil, err
	}
	if p.DefaultBranch == "" {
		p.DefaultBranch = "main"
	}
	if err := format.ValidateDefaultBranch(p.DefaultBranch); err != nil {
		return nil, err
	}
	if p.ObjectFormat == "" {
		p.ObjectFormat = format.ObjectFormatSHA1
	}
	if !format.ValidObjectFormat(p.ObjectFormat) {
		return nil, fmt.Errorf("object_format must be sha1 or sha256")
	}
	storages := append([]string(nil), p.Storages...)
	if len(storages) == 0 && p.Storage != "" {
		storages = []string{p.Storage}
	}
	if len(storages) == 0 {
		return nil, fmt.Errorf("at least one storage connection is required")
	}
	seen := map[string]bool{}
	for _, sid := range storages {
		if err := format.ValidateStorageID(sid); err != nil {
			return nil, err
		}
		if seen[sid] {
			return nil, fmt.Errorf("duplicate storage connection %q", sid)
		}
		seen[sid] = true
		if _, err := m.sm.entry(sid); err != nil {
			return nil, err
		}
	}
	sort.Strings(storages)

	// Reject duplicate logical identities locally.
	for _, existing := range m.metasSorted() {
		if existing.Owner == p.Owner && existing.Name == p.Name {
			return nil, ErrRepoNameConflict
		}
	}
	repoID, err := format.NewRepoID()
	if err != nil {
		return nil, err
	}
	created := map[string]*format.State{}
	rollback := func() {
		for sid := range created {
			_ = m.txn.DeleteRepo(context.Background(), txn.RepoRef{StorageID: sid, Owner: p.Owner, Name: p.Name}, -1)
		}
	}
	for _, sid := range storages {
		st, err := m.txn.CreateRepo(ctx, sid, txn.CreateRepoParams{
			RepoID: repoID, Owner: p.Owner, Name: p.Name, Description: p.Description,
			DefaultBranch: p.DefaultBranch, ObjectFormat: p.ObjectFormat,
		})
		if err != nil {
			rollback()
			return nil, err
		}
		created[sid] = st
	}
	now := m.now().UTC()
	meta := &LocalRepoMeta{
		Schema: localRepoSchema, RepoID: repoID, Owner: p.Owner, Name: p.Name,
		Description: p.Description, DefaultBranch: p.DefaultBranch, ObjectFormat: p.ObjectFormat,
		CreatedAt: now, UpdatedAt: now, Connections: storages,
	}
	if err := os.MkdirAll(filepath.Dir(m.gitDir(repoID)), 0o700); err != nil {
		rollback()
		return nil, err
	}
	if err := gitx.InitMirror(ctx, m.git, m.gitDir(repoID), p.ObjectFormat, p.DefaultBranch, m.hooksDir); err != nil {
		rollback()
		return nil, err
	}
	if err := m.saveMetaLocked(meta); err != nil {
		rollback()
		_ = os.RemoveAll(filepath.Dir(m.gitDir(repoID)))
		return nil, err
	}
	if err := m.initQueueForNewRepo(ctx, meta, created); err != nil {
		rollback()
		m.mu.Lock()
		delete(m.metas, repoID)
		m.mu.Unlock()
		_ = os.RemoveAll(filepath.Dir(m.gitDir(repoID)))
		return nil, err
	}
	m.emitRepoEvent(repoID, "", "created")
	return meta, nil
}

// PatchRepo updates per-repository metadata (owner is independent per repo and
// editable at any time) and enqueues propagation to every cloud connection.
func (m *RepoManager) PatchRepo(ctx context.Context, meta *LocalRepoMeta, patch txn.MetaPatch) (*LocalRepoMeta, error) {
	unlock := m.LockRepo(meta.RepoID)
	defer unlock()
	cur, ok := m.metaCopy(meta.RepoID)
	if !ok {
		return nil, ErrRepoNotFound
	}
	if patch.Owner != nil && *patch.Owner != cur.Owner {
		if err := format.ValidateOwner(*patch.Owner); err != nil {
			return nil, err
		}
		for _, other := range m.metasSorted() {
			if other.RepoID != cur.RepoID && other.Owner == *patch.Owner && other.Name == cur.Name {
				return nil, ErrRepoNameConflict
			}
		}
	}
	if patch.Description != nil {
		if err := format.ValidateDescription(*patch.Description); err != nil {
			return nil, err
		}
	}
	if patch.DefaultBranch != nil {
		if err := format.ValidateDefaultBranch(*patch.DefaultBranch); err != nil {
			return nil, err
		}
	}
	gitDir, err := m.ensureLocalGitLocked(ctx, cur)
	if err != nil {
		return nil, err
	}
	if err := m.ensureQueueBaselineLocked(ctx, cur); err != nil {
		return nil, err
	}
	old := cur.copy()
	if patch.Owner != nil {
		cur.Owner = *patch.Owner
	}
	if patch.Description != nil {
		cur.Description = *patch.Description
	}
	if patch.DefaultBranch != nil {
		cur.DefaultBranch = *patch.DefaultBranch
	}
	cur.UpdatedAt = m.now().UTC()
	if err := m.saveMetaLocked(cur); err != nil {
		return nil, err
	}
	if cur.DefaultBranch != old.DefaultBranch {
		if err := gitx.EnforceMirrorConfig(ctx, m.git, gitDir, cur.DefaultBranch, m.hooksDir); err != nil {
			_ = m.saveMetaLocked(old)
			return nil, err
		}
	}
	if err := m.enqueueLocalChangeLocked(ctx, cur, format.ReasonWeb, ""); err != nil {
		_ = m.saveMetaLocked(old)
		return nil, err
	}
	m.emitRepoEvent(cur.RepoID, "", "updated")
	return cur.copy(), nil
}

func (m *RepoManager) deleteCloudCopy(ctx context.Context, storageID, name, owner string) error {
	b, err := m.sm.Backend(storageID)
	if err != nil {
		return err
	}
	ref := txn.RepoRef{StorageID: storageID, Owner: owner, Name: name}
	_, _, rerr := txn.ReadState(ctx, b, name)
	switch {
	case rerr == nil:
		return m.txn.DeleteRepo(ctx, ref, -1)
	case errors.Is(rerr, txn.ErrRepoNotFound), errors.Is(rerr, txn.ErrRepoCorrupt):
		return m.txn.CleanupRepoPrefix(ctx, ref, b)
	default:
		return rerr
	}
}

// DeleteRepo removes all connected cloud copies and local repository state.
func (m *RepoManager) DeleteRepo(ctx context.Context, repoID string) error {
	unlock := m.LockRepo(repoID)
	defer unlock()
	meta, ok := m.metaCopy(repoID)
	if !ok {
		return ErrRepoNotFound
	}
	// Cancel in-flight workers for all targets (including stale queue targets).
	for _, sid := range meta.Connections {
		if m.worker != nil {
			_ = m.worker.CancelTarget(ctx, repoID, sid)
		}
	}
	if q, err := m.loadQueue(repoID); err == nil {
		for sid := range q.Targets {
			if m.worker != nil {
				_ = m.worker.CancelTarget(ctx, repoID, sid)
			}
		}
	}
	var errs []string
	for _, sid := range meta.Connections {
		if err := m.deleteCloudCopy(ctx, sid, meta.Name, meta.Owner); err != nil {
			errs = append(errs, sid+": "+err.Error())
			continue
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("delete cloud copies failed: %s", strings.Join(errs, "; "))
	}
	for _, sid := range meta.Connections {
		_ = m.cache.RemoveMirror(sid, meta.Name)
	}
	m.mu.Lock()
	delete(m.metas, repoID)
	m.mu.Unlock()
	_ = os.Remove(m.metaPath(repoID))
	_ = os.RemoveAll(filepath.Dir(m.gitDir(repoID)))
	_ = os.RemoveAll(filepath.Join(m.paths.QueueDir, repoID))
	m.emitRepoEvent(repoID, "", "deleted")
	return nil
}

// AddConnection attaches another cloud connection and starts a full per-file
// background copy from the local working repository (which shares RepoID).
func (m *RepoManager) AddConnection(ctx context.Context, repoID, storageID string) (*LocalRepoMeta, error) {
	unlock := m.LockRepo(repoID)
	defer unlock()
	meta, ok := m.metaCopy(repoID)
	if !ok {
		return nil, ErrRepoNotFound
	}
	if err := format.ValidateStorageID(storageID); err != nil {
		return nil, err
	}
	if _, err := m.sm.entry(storageID); err != nil {
		return nil, err
	}
	if meta.hasConnection(storageID) {
		return nil, ErrStorageAlreadyConnected
	}
	gitDir, err := m.ensureLocalGitLocked(ctx, meta)
	if err != nil {
		return nil, err
	}
	_ = gitDir
	// Inspect target storage copy.
	b, err := m.sm.Backend(storageID)
	if err != nil {
		return nil, err
	}
	existing, _, rerr := txn.ReadState(ctx, b, meta.Name)
	switch {
	case rerr == nil:
		if existing.RepoID != meta.RepoID || existing.Name != meta.Name {
			return nil, ErrRepoNameConflict
		}
		// Same repo_id already present: link it; queue will converge content.
	case errors.Is(rerr, txn.ErrRepoNotFound):
		if _, err := m.txn.CreateRepo(ctx, storageID, txn.CreateRepoParams{
			RepoID: meta.RepoID, Owner: meta.Owner, Name: meta.Name, Description: meta.Description,
			DefaultBranch: meta.DefaultBranch, ObjectFormat: meta.ObjectFormat,
		}); err != nil {
			return nil, err
		}
	case errors.Is(rerr, txn.ErrRepoCorrupt):
		return nil, txn.ErrRepoCorrupt
	default:
		return nil, rerr
	}
	// Pick a source connection state for queue initialization.
	var sourceStorage string
	var sourceState *format.State
	for _, sid := range meta.Connections {
		sb, berr := m.sm.Backend(sid)
		if berr != nil {
			continue
		}
		st, _, serr := txn.ReadState(ctx, sb, meta.Name)
		if serr == nil {
			sourceStorage = sid
			sourceState = st
			break
		}
	}
	meta.Connections = append(meta.Connections, storageID)
	meta.UpdatedAt = m.now().UTC()
	if err := m.saveMetaLocked(meta); err != nil {
		return nil, err
	}
	if err := m.addConnectionQueueLocked(ctx, meta, storageID, sourceState, sourceStorage); err != nil {
		// Roll back registry link; cloud state may remain empty/valid same repo_id.
		meta.Connections = removeString(meta.Connections, storageID)
		meta.UpdatedAt = m.now().UTC()
		_ = m.saveMetaLocked(meta)
		return nil, err
	}
	m.emitRepoEvent(repoID, storageID, "connection_added")
	return meta.copy(), nil
}

// RemoveConnection deletes the cloud copy and detaches it. The last connection
// cannot be removed (delete the repository instead).
func (m *RepoManager) RemoveConnection(ctx context.Context, repoID, storageID string) (*LocalRepoMeta, error) {
	unlock := m.LockRepo(repoID)
	defer unlock()
	meta, ok := m.metaCopy(repoID)
	if !ok {
		return nil, ErrRepoNotFound
	}
	if !meta.hasConnection(storageID) {
		return nil, ErrConnectionNotFound
	}
	if len(meta.Connections) <= 1 {
		return nil, ErrLastConnection
	}
	if m.worker != nil {
		if err := m.worker.CancelTarget(ctx, repoID, storageID); err != nil {
			return nil, err
		}
	}
	if err := m.deleteCloudCopy(ctx, storageID, meta.Name, meta.Owner); err != nil {
		return nil, err
	}
	qmu := m.queueLock(repoID)
	qmu.Lock()
	if q, err := m.loadQueueLocked(repoID); err == nil {
		delete(q.Targets, storageID)
		_ = m.saveQueueLocked(q)
	}
	_ = os.RemoveAll(m.stagingDir(repoID, storageID))
	qmu.Unlock()
	meta.Connections = removeString(meta.Connections, storageID)
	meta.UpdatedAt = m.now().UTC()
	if err := m.saveMetaLocked(meta); err != nil {
		return nil, err
	}
	m.emitRepoEvent(repoID, storageID, "connection_removed")
	return meta.copy(), nil
}

func (m *RepoManager) RetryConnection(ctx context.Context, repoID, storageID string) (*LocalRepoMeta, error) {
	unlock := m.LockRepo(repoID)
	defer unlock()
	meta, ok := m.metaCopy(repoID)
	if !ok {
		return nil, ErrRepoNotFound
	}
	if !meta.hasConnection(storageID) {
		return nil, ErrConnectionNotFound
	}
	qmu := m.queueLock(repoID)
	qmu.Lock()
	q, err := m.loadQueueLocked(repoID)
	if err != nil {
		qmu.Unlock()
		return nil, err
	}
	if t := q.Targets[storageID]; t != nil {
		t.Status = "queued"
		t.LastError = ""
		t.Attempts = 0
		t.UpdatedAt = m.now().UTC()
		_ = m.saveQueueLocked(q)
	}
	qmu.Unlock()
	if m.worker != nil {
		m.worker.WakeTarget(repoID, storageID)
	}
	return meta, nil
}

func removeString(list []string, want string) []string {
	out := list[:0]
	for _, v := range list {
		if v != want {
			out = append(out, v)
		}
	}
	return out
}

// CreateRepoForSeed creates a logical repository directly (used by test/e2e seeds).
func (m *RepoManager) CreateRepoForSeed(ctx context.Context, owner, name, description, defaultBranch, objectFormat string, storages []string) (*LocalRepoMeta, error) {
	return m.CreateRepo(ctx, createRepoRequest{
		Storages: storages, Owner: owner, Name: name, Description: description,
		DefaultBranch: defaultBranch, ObjectFormat: objectFormat,
	}, "")
}

// refreshLocalFromCloudLocked pulls newer cloud commits created by another
// GitOL instance into the local working repository when this instance has no
// unsynced local changes. Caller holds the repo operation lock. Errors are
// best-effort: offline operation keeps serving the local cached repository.
func (m *RepoManager) refreshLocalFromCloudLocked(ctx context.Context, meta *LocalRepoMeta) error {
	gitDir := m.gitDir(meta.RepoID)
	if !gitx.IsValidMirror(ctx, m.git, gitDir) {
		return nil
	}
	qmu := m.queueLock(meta.RepoID)
	qmu.Lock()
	q, err := m.loadQueueLocked(meta.RepoID)
	qmu.Unlock()
	if err != nil || q.Desired == nil {
		return nil
	}
	// Local pending or failed uploads mean local changes win; do not overwrite.
	for _, t := range q.Targets {
		if len(t.Pending) > 0 || t.DesiredRevision != q.Desired.Revision || t.Status == "error" || t.Status == "uploading" || t.Status == "queued" {
			return nil
		}
	}
	var bestSid string
	var bestBackend storage.Backend
	var bestState *format.State
	var bestRefs map[string]string
	for _, sid := range meta.Connections {
		b, berr := m.sm.Backend(sid)
		if berr != nil {
			continue
		}
		rctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		st, _, rerr := txn.ReadState(rctx, b, meta.Name)
		cancel()
		if rerr != nil {
			continue
		}
		if bestState != nil && st.Generation <= bestState.Generation {
			continue
		}
		refs := map[string]string{}
		if st.Snapshot != nil {
			sctx, scancel := context.WithTimeout(ctx, 8*time.Second)
			snap, serr := txn.LoadSnapshot(sctx, b, meta.Name, *st.Snapshot)
			scancel()
			if serr != nil {
				continue
			}
			refs = snap.Refs
		}
		bestSid, bestBackend, bestState, bestRefs = sid, b, st, refs
	}
	if bestState == nil {
		return nil
	}
	matchMeta := bestState.Owner == meta.Owner && bestState.Description == meta.Description && bestState.DefaultBranch == meta.DefaultBranch
	targetGen := 0
	if t := q.Targets[bestSid]; t != nil {
		targetGen = t.CommittedGeneration
	}
	if bestState.Generation <= targetGen && format.SnapshotRefsEqual(bestRefs, q.Desired.Refs) && matchMeta {
		return nil
	}
	if format.SnapshotRefsEqual(bestRefs, q.Desired.Refs) && matchMeta {
		// Same content; just record newer observed generation.
		qmu.Lock()
		if t := q.Targets[bestSid]; t != nil {
			t.CommittedGeneration = bestState.Generation
		}
		_ = m.saveQueueLocked(q)
		qmu.Unlock()
		return nil
	}
	sctx, scancel := context.WithTimeout(ctx, 2*time.Minute)
	err = repo.MaterializeMirror(sctx, m.git, m.hooksDir, gitDir, bestBackend, meta.Name, bestState)
	scancel()
	if err != nil {
		return nil
	}
	cur, ok := m.metaCopy(meta.RepoID)
	if !ok {
		return ErrRepoNotFound
	}
	cur.Owner = bestState.Owner
	cur.Description = bestState.Description
	cur.DefaultBranch = bestState.DefaultBranch
	cur.UpdatedAt = m.now().UTC()
	if err := m.saveMetaLocked(cur); err != nil {
		return err
	}
	*meta = *cur
	desired, derr := m.buildDesiredForMeta(ctx, cur, format.ReasonPush)
	if derr != nil {
		return derr
	}
	now := m.now().UTC()
	qmu.Lock()
	defer qmu.Unlock()
	q2, lerr := m.loadQueueLocked(meta.RepoID)
	if lerr != nil {
		return lerr
	}
	if q2.Desired == nil {
		return nil
	}
	rev := q2.Desired.Revision + 1
	desired.Revision = rev
	q2.Desired = desired
	files := allDesiredFiles(desired)
	for _, sid := range cur.Connections {
		t := q2.target(sid)
		t.Pending = nil
		t.Status = "idle"
		t.DesiredRevision = rev
		t.UpdatedAt = now
		t.LastSyncedAt = &now
		t.LastError = ""
		t.Attempts = 0
		if sid == bestSid {
			t.CommittedGeneration = bestState.Generation
			continue
		}
		// Check whether other connections already match; if not, copy all files.
		matches := false
		if b, berr := m.sm.Backend(sid); berr == nil {
			if st, _, rerr := txn.ReadState(ctx, b, meta.Name); rerr == nil {
				t.CommittedGeneration = st.Generation
				refs := map[string]string{}
				if st.Snapshot != nil {
					if snap, serr := txn.LoadSnapshot(ctx, b, meta.Name, *st.Snapshot); serr == nil {
						refs = snap.Refs
					}
				}
				if format.SnapshotRefsEqual(refs, desired.Refs) && st.Owner == cur.Owner && st.Description == cur.Description && st.DefaultBranch == cur.DefaultBranch {
					matches = true
				}
			}
		}
		if !matches {
			t.Status = "queued"
			t.DesiredRevision = 0
			for _, qf := range files {
				t.Pending = append(t.Pending, qf)
			}
			sort.Slice(t.Pending, func(i, j int) bool { return t.Pending[i].key() < t.Pending[j].key() })
		}
	}
	if err := m.saveRevisionFileLocked(meta.RepoID, desired); err != nil {
		return err
	}
	if err := m.saveQueueLocked(q2); err != nil {
		return err
	}
	m.notifyQueue(meta.RepoID, "")
	m.emitRepoEvent(meta.RepoID, bestSid, "synced")
	return nil
}
