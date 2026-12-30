package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/core/repo"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/txn"
)

const queueSchema = "gitol.queue.v2"

// DesiredState is the latest locally accepted repository state that every
// connected cloud copy should converge to.
type DesiredState struct {
	Revision      int                `json:"revision"`
	Owner         string             `json:"owner"`
	Description   string             `json:"description"`
	DefaultBranch string             `json:"default_branch"`
	Refs          map[string]string  `json:"refs"`
	RefCommits    map[string]string  `json:"ref_commits,omitempty"`
	CommitTrees   map[string]string  `json:"commit_trees,omitempty"`
	Objects       []format.ObjectRef `json:"objects,omitempty"`
	Blobs         []format.BlobRef   `json:"blobs,omitempty"`
	Trees         []string           `json:"trees,omitempty"`
	Reason        string             `json:"reason"`
	CreatedAt     time.Time          `json:"created_at"`
	Writer        string             `json:"writer"`
}

// QueuedFile is one immutable file in a cloud copy's per-file upload queue.
type QueuedFile struct {
	Kind   string `json:"kind"` // blob, object or tree
	OID    string `json:"oid"`
	Type   string `json:"type,omitempty"` // object type (commit/tree/tag)
	Size   int64  `json:"size"`
	Digest string `json:"digest,omitempty"` // sha256 hex of the exact cloud file bytes
}

func (q QueuedFile) key() string { return q.Kind + ":" + q.OID }

// TargetQueue tracks convergence of one connected cloud copy.
type TargetQueue struct {
	StorageID           string       `json:"storage_id"`
	Status              string       `json:"status"` // idle, queued, uploading, error
	DesiredRevision     int          `json:"desired_revision"`
	Pending             []QueuedFile `json:"pending,omitempty"`
	LastError           string       `json:"last_error,omitempty"`
	Attempts            int          `json:"attempts"`
	UpdatedAt           time.Time    `json:"updated_at"`
	LastSyncedAt        *time.Time   `json:"last_synced_at,omitempty"`
	CommittedGeneration int          `json:"committed_generation,omitempty"`
}

// QueueState is the durable local queue document for one logical repository.
type QueueState struct {
	Schema  string                  `json:"schema"`
	RepoID  string                  `json:"repo_id"`
	Desired *DesiredState           `json:"desired,omitempty"`
	Targets map[string]*TargetQueue `json:"targets"`
}

func newQueueState(repoID string) *QueueState {
	return &QueueState{Schema: queueSchema, RepoID: repoID, Targets: map[string]*TargetQueue{}}
}

func (q *QueueState) clone() *QueueState {
	if q == nil {
		return nil
	}
	b, _ := json.Marshal(q)
	var out QueueState
	_ = json.Unmarshal(b, &out)
	if out.Targets == nil {
		out.Targets = map[string]*TargetQueue{}
	}
	return &out
}

func (m *RepoManager) queueFilePath(repoID string) string {
	return filepath.Join(m.paths.QueueDir, repoID, "queue.json")
}

func (m *RepoManager) revisionsDir(repoID string) string {
	return filepath.Join(m.paths.QueueDir, repoID, "revisions")
}

func (m *RepoManager) stagingDir(repoID, storageID string) string {
	return filepath.Join(m.paths.QueueDir, repoID, "staging", storageID)
}

func (q *QueueState) target(storageID string) *TargetQueue {
	t := q.Targets[storageID]
	if t == nil {
		t = &TargetQueue{StorageID: storageID, Status: "idle"}
		q.Targets[storageID] = t
	}
	return t
}

func (m *RepoManager) queueLock(repoID string) *sync.Mutex {
	m.queueMuMu.Lock()
	defer m.queueMuMu.Unlock()
	mu := m.queueMu[repoID]
	if mu == nil {
		mu = &sync.Mutex{}
		m.queueMu[repoID] = mu
	}
	return mu
}

func (m *RepoManager) loadQueue(repoID string) (*QueueState, error) {
	data, err := os.ReadFile(m.queueFilePath(repoID))
	if errors.Is(err, os.ErrNotExist) {
		return newQueueState(repoID), nil
	}
	if err != nil {
		return nil, err
	}
	var q QueueState
	if err := json.Unmarshal(data, &q); err != nil {
		return nil, fmt.Errorf("parse queue state: %w", err)
	}
	if q.Targets == nil {
		q.Targets = map[string]*TargetQueue{}
	}
	q.RepoID = repoID
	q.Schema = queueSchema
	return &q, nil
}

func writeJSONAtomic(path string, v any, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil { //nolint:gosec // path is built from validated repo/storage IDs under data_dir
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path) //nolint:gosec // temp file and destination are under service-owned data_dir
}

// loadQueueLocked requires the caller to hold the repo queue lock.
func (m *RepoManager) loadQueueLocked(repoID string) (*QueueState, error) {
	return m.loadQueue(repoID)
}

func (m *RepoManager) saveQueueLocked(q *QueueState) error {
	q.Schema = queueSchema
	if q.Targets == nil {
		q.Targets = map[string]*TargetQueue{}
	}
	return writeJSONAtomic(m.queueFilePath(q.RepoID), q, 0o600)
}

func allDesiredFiles(d *DesiredState) map[string]QueuedFile {
	out := map[string]QueuedFile{}
	if d == nil {
		return out
	}
	for _, o := range d.Objects {
		qf := QueuedFile{Kind: "object", OID: o.OID, Type: o.Type, Size: o.Size}
		out[qf.key()] = qf
	}
	for _, bl := range d.Blobs {
		qf := QueuedFile{Kind: "blob", OID: bl.OID, Size: bl.Size}
		out[qf.key()] = qf
	}
	for _, tree := range d.Trees {
		qf := QueuedFile{Kind: "tree", OID: tree}
		out[qf.key()] = qf
	}
	return out
}

func (m *RepoManager) buildDesiredForMeta(ctx context.Context, meta *LocalRepoMeta, reason string) (*DesiredState, error) {
	gitDir := m.gitDir(meta.RepoID)
	refs, err := gitx.ListMirrorRefs(ctx, m.git, gitDir)
	if err != nil {
		return nil, err
	}
	if err := gitx.ValidateRefs(refs); err != nil {
		return nil, err
	}
	inv, err := gitx.BuildSnapshotObjects(ctx, m.git, gitDir, refs, meta.ObjectFormat)
	if err != nil {
		return nil, err
	}
	trees := uniqueSortedTreeIDs(inv.CommitTrees)
	refsCopy := make(map[string]string, len(refs))
	for k, v := range refs {
		refsCopy[k] = v
	}
	return &DesiredState{
		Owner: meta.Owner, Description: meta.Description, DefaultBranch: meta.DefaultBranch,
		Refs: refsCopy, RefCommits: inv.RefCommits, CommitTrees: inv.CommitTrees,
		Objects: inv.Objects, Blobs: inv.Blobs, Trees: trees,
		Reason: reason, CreatedAt: m.now().UTC(), Writer: m.instanceID,
	}, nil
}

func uniqueSortedTreeIDs(commitTrees map[string]string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(commitTrees))
	for _, tree := range commitTrees {
		if !seen[tree] {
			seen[tree] = true
			out = append(out, tree)
		}
	}
	sort.Strings(out)
	return out
}

func (d *DesiredState) snapshotWrite() txn.SnapshotWrite {
	reason := d.Reason
	if reason == "" {
		reason = format.ReasonWeb
	}
	return txn.SnapshotWrite{
		Refs: d.Refs, RefCommits: d.RefCommits, CommitTrees: d.CommitTrees,
		Objects: d.Objects, Blobs: d.Blobs, Reason: reason, CreatedAt: d.CreatedAt, Writer: d.Writer,
	}
}

func (d *DesiredState) metaPatch() txn.MetaPatch {
	owner, desc, branch := d.Owner, d.Description, d.DefaultBranch
	return txn.MetaPatch{Owner: &owner, Description: &desc, DefaultBranch: &branch}
}

func (m *RepoManager) saveRevisionFileLocked(repoID string, d *DesiredState) error {
	path := filepath.Join(m.revisionsDir(repoID), fmt.Sprintf("%06d.json", d.Revision))
	return writeJSONAtomic(path, d, 0o600)
}

// initQueueForNewRepo creates an initial idle queue whose desired state matches
// the freshly created empty cloud copies.
func (m *RepoManager) initQueueForNewRepo(ctx context.Context, meta *LocalRepoMeta, cloudStates map[string]*format.State) error {
	desired, err := m.buildDesiredForMeta(ctx, meta, format.ReasonWeb)
	if err != nil {
		return err
	}
	desired.Revision = 1
	q := newQueueState(meta.RepoID)
	q.Desired = desired
	now := m.now().UTC()
	for storageID, st := range cloudStates {
		t := q.target(storageID)
		t.Status = "idle"
		t.DesiredRevision = 1
		t.CommittedGeneration = st.Generation
		t.UpdatedAt = now
		t.LastSyncedAt = &now
	}
	mu := m.queueLock(meta.RepoID)
	mu.Lock()
	defer mu.Unlock()
	if err := m.saveRevisionFileLocked(meta.RepoID, desired); err != nil {
		return err
	}
	if err := m.saveQueueLocked(q); err != nil {
		return err
	}
	m.notifyQueue(meta.RepoID, "")
	return nil
}

// enqueueLocalChangeLocked records a new desired revision after local Git or
// metadata changed. Caller holds the per-repo operation lock.
func (m *RepoManager) enqueueLocalChangeLocked(ctx context.Context, meta *LocalRepoMeta, reason string, fullForStorage string) error {
	desired, err := m.buildDesiredForMeta(ctx, meta, reason)
	if err != nil {
		return err
	}
	mu := m.queueLock(meta.RepoID)
	mu.Lock()
	defer mu.Unlock()
	q, err := m.loadQueueLocked(meta.RepoID)
	if err != nil {
		return err
	}
	prev := q.Desired
	rev := 1
	if prev != nil {
		rev = prev.Revision + 1
	}
	desired.Revision = rev
	now := m.now().UTC()
	oldFiles := allDesiredFiles(prev)
	newFiles := allDesiredFiles(desired)
	for _, sid := range meta.Connections {
		if q.Targets[sid] == nil {
			t := q.target(sid)
			t.Status = "queued"
			t.UpdatedAt = now
		}
	}
	for sid := range q.Targets {
		if sid == fullForStorage {
			continue // caller fills this target with a full copy
		}
		t := q.Targets[sid]
		// Drop pending files no longer needed by the new desired state.
		kept := t.Pending[:0]
		for _, p := range t.Pending {
			if _, ok := newFiles[p.key()]; ok {
				kept = append(kept, p)
			} else {
				_ = os.Remove(m.stagedFilePath(meta.RepoID, sid, p))
			}
		}
		t.Pending = kept
		have := map[string]bool{}
		for _, p := range t.Pending {
			have[p.key()] = true
		}
		var added []QueuedFile
		for key, qf := range newFiles {
			if _, existed := oldFiles[key]; existed {
				continue
			}
			if have[key] {
				continue
			}
			t.Pending = append(t.Pending, qf)
			have[key] = true
			added = append(added, qf)
		}
		sort.Slice(t.Pending, func(i, j int) bool { return t.Pending[i].key() < t.Pending[j].key() })
		// Stage newly needed files into per-target staging directories. Failures
		// are retried by the background worker from the durable local Git repo.
		for _, qf := range added {
			staged, serr := m.stageFileLocked(ctx, meta, sid, qf)
			if serr == nil {
				m.replacePendingFile(t, staged)
			}
		}
		t.Status = "queued"
		t.LastError = ""
		t.UpdatedAt = now
	}
	q.Desired = desired
	if err := m.saveRevisionFileLocked(meta.RepoID, desired); err != nil {
		return err
	}
	if err := m.saveQueueLocked(q); err != nil {
		return err
	}
	m.notifyQueue(meta.RepoID, "")
	return nil
}

func (m *RepoManager) replacePendingFile(t *TargetQueue, staged QueuedFile) {
	for i := range t.Pending {
		if t.Pending[i].key() == staged.key() {
			t.Pending[i] = staged
			return
		}
	}
}

// addConnectionQueueLocked creates or resets a target that must receive a full
// copy of the current desired state. Caller holds the repo operation lock.
func (m *RepoManager) addConnectionQueueLocked(ctx context.Context, meta *LocalRepoMeta, storageID string, sourceState *format.State, sourceStorage string) error {
	// Ensure a desired state exists (discovered repos may not have a queue yet).
	mu := m.queueLock(meta.RepoID)
	mu.Lock()
	q, err := m.loadQueueLocked(meta.RepoID)
	if err != nil {
		mu.Unlock()
		return err
	}
	if q.Desired == nil {
		desired, derr := m.buildDesiredForMeta(ctx, meta, format.ReasonWeb)
		if derr != nil {
			mu.Unlock()
			return derr
		}
		desired.Revision = 1
		q.Desired = desired
		// Record the pre-existing source connection as already synced.
		if sourceStorage != "" && sourceState != nil {
			t := q.target(sourceStorage)
			t.Status = "idle"
			t.DesiredRevision = desired.Revision
			t.CommittedGeneration = sourceState.Generation
			now := m.now().UTC()
			t.UpdatedAt = now
			t.LastSyncedAt = &now
		}
		if err := m.saveRevisionFileLocked(meta.RepoID, desired); err != nil {
			mu.Unlock()
			return err
		}
	}
	desired := q.Desired
	t := q.target(storageID)
	now := m.now().UTC()
	t.Pending = nil
	t.Status = "queued"
	t.DesiredRevision = 0
	t.LastError = ""
	t.Attempts = 0
	t.UpdatedAt = now
	files := allDesiredFiles(desired)
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		qf := files[k]
		if staged, serr := m.stageFileLocked(ctx, meta, storageID, qf); serr == nil {
			qf = staged
		}
		t.Pending = append(t.Pending, qf)
	}
	if err := m.saveQueueLocked(q); err != nil {
		mu.Unlock()
		return err
	}
	mu.Unlock()
	m.notifyQueue(meta.RepoID, storageID)
	return nil
}

func (m *RepoManager) stagedFilePath(repoID, storageID string, qf QueuedFile) string {
	return filepath.Join(m.stagingDir(repoID, storageID), qf.Kind+"-"+qf.OID)
}

func fileSHA256(path string) (digest string, size int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// stageFileLocked materializes one immutable file into the per-target upload
// staging directory from the local Git repository and returns its digest.
// Caller holds the queue lock (local Git objects are immutable).
func (m *RepoManager) stageFileLocked(ctx context.Context, meta *LocalRepoMeta, storageID string, qf QueuedFile) (QueuedFile, error) {
	dst := m.stagedFilePath(meta.RepoID, storageID, qf)
	if _, err := os.Stat(dst); err == nil {
		digest, size, herr := fileSHA256(dst)
		if herr != nil {
			return qf, herr
		}
		if qf.Size > 0 && size != qf.Size && qf.Kind != "tree" {
			return qf, fmt.Errorf("staged file %s size mismatch", dst)
		}
		qf.Size, qf.Digest = size, digest
		return qf, nil
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return qf, err
	}
	tmp, err := os.CreateTemp(dir, ".stage-*")
	if err != nil {
		return qf, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	hash := sha256.New()
	var size int64
	switch qf.Kind {
	case "blob":
		cw := &countWriter{w: io.MultiWriter(tmp, hash)}
		if err := gitx.StreamObject(ctx, m.git, m.gitDir(meta.RepoID), "blob", qf.OID, cw); err != nil {
			tmp.Close()
			return qf, err
		}
		size = cw.n
		if qf.Size > 0 && size != qf.Size {
			tmp.Close()
			return qf, fmt.Errorf("blob %s size mismatch: git %d snapshot %d", qf.OID, size, qf.Size)
		}
		qf.Size = size
	case "object":
		typ, data, rerr := gitx.ReadObject(ctx, m.git, m.gitDir(meta.RepoID), qf.OID)
		if rerr != nil {
			tmp.Close()
			return qf, rerr
		}
		if qf.Type != "" && typ != qf.Type {
			tmp.Close()
			return qf, fmt.Errorf("object %s type mismatch: got %s want %s", qf.OID, typ, qf.Type)
		}
		oid, loose, merr := gitx.MakeLooseObject(typ, data, meta.ObjectFormat)
		if merr != nil {
			tmp.Close()
			return qf, merr
		}
		if oid != qf.OID {
			tmp.Close()
			return qf, fmt.Errorf("object %s oid mismatch: got %s", qf.OID, oid)
		}
		if _, err := tmp.Write(loose); err != nil {
			tmp.Close()
			return qf, err
		}
		_, _ = hash.Write(loose)
		size = int64(len(loose))
		qf.Size = size
		qf.Type = typ
	case "tree":
		idx, terr := gitx.TreeIndexForTree(ctx, m.git, m.gitDir(meta.RepoID), qf.OID, meta.ObjectFormat)
		if terr != nil {
			tmp.Close()
			return qf, terr
		}
		data, merr := format.Marshal(idx)
		if merr != nil {
			tmp.Close()
			return qf, merr
		}
		if _, err := tmp.Write(data); err != nil {
			tmp.Close()
			return qf, err
		}
		_, _ = hash.Write(data)
		size = int64(len(data))
		qf.Size = size
	default:
		tmp.Close()
		return qf, fmt.Errorf("unknown queue kind %q", qf.Kind)
	}
	qf.Digest = hex.EncodeToString(hash.Sum(nil))
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return qf, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return qf, err
	}
	if err := tmp.Close(); err != nil {
		return qf, err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return qf, err
	}
	return qf, nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// ---- Queue worker ----

type targetRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// QueueWorker drains per-target upload queues in the background with retries.
type QueueWorker struct {
	rm      *RepoManager
	baseCtx context.Context
	wake    chan struct{}
	wg      sync.WaitGroup

	mu      sync.Mutex
	active  map[string]*targetRun
	retryAt map[string]time.Time
	retryN  map[string]int
	closed  bool
}

func newQueueWorker(rm *RepoManager) *QueueWorker {
	return &QueueWorker{
		rm: rm, wake: make(chan struct{}, 1),
		active: map[string]*targetRun{}, retryAt: map[string]time.Time{}, retryN: map[string]int{},
	}
}

func (w *QueueWorker) Start(ctx context.Context) {
	w.baseCtx = ctx
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.wake:
			case <-ticker.C:
			}
			w.scheduleDue(ctx)
		}
	}()
}

func (w *QueueWorker) Notify(repoID, storageID string) {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *QueueWorker) scheduleDue(ctx context.Context) {
	repos := w.rm.listRepoIDs()
	now := time.Now()
	for _, repoID := range repos {
		qmu := w.rm.queueLock(repoID)
		qmu.Lock()
		q, err := w.rm.loadQueueLocked(repoID)
		qmu.Unlock()
		if err != nil || q.Desired == nil {
			continue
		}
		for sid, t := range q.Targets {
			key := repoID + "\x00" + sid
			w.mu.Lock()
			if _, busy := w.active[key]; busy {
				w.mu.Unlock()
				continue
			}
			due := true
			if t.Status == "idle" && t.DesiredRevision == q.Desired.Revision && len(t.Pending) == 0 {
				due = false
			}
			if retry, ok := w.retryAt[key]; ok && now.Before(retry) {
				due = false
			}
			if !due {
				w.mu.Unlock()
				continue
			}
			runCtx, cancel := context.WithCancel(ctx)
			run := &targetRun{cancel: cancel, done: make(chan struct{})}
			w.active[key] = run
			w.mu.Unlock()
			w.wg.Add(1)
			go func(repoID, sid, key string, run *targetRun, runCtx context.Context) {
				defer w.wg.Done()
				defer close(run.done)
				err := w.processTarget(runCtx, repoID, sid)
				w.mu.Lock()
				delete(w.active, key)
				if err != nil && runCtx.Err() == nil {
					w.retryN[key]++
					n := w.retryN[key]
					backoff := time.Second << min(n-1, 4)
					if backoff > 30*time.Second {
						backoff = 30 * time.Second
					}
					w.retryAt[key] = time.Now().Add(backoff)
				} else {
					if err == nil {
						w.retryN[key] = 0
						delete(w.retryAt, key)
					}
				}
				w.mu.Unlock()
			}(repoID, sid, key, run, runCtx)
		}
	}
}

func (w *QueueWorker) Close() {
	w.mu.Lock()
	w.closed = true
	for _, r := range w.active {
		r.cancel()
	}
	w.mu.Unlock()
	w.wg.Wait()
}

// CancelTarget cancels any in-flight worker for a target and optionally waits.
func (w *QueueWorker) CancelTarget(ctx context.Context, repoID, storageID string) error {
	key := repoID + "\x00" + storageID
	w.mu.Lock()
	run := w.active[key]
	if run != nil {
		run.cancel()
	}
	delete(w.retryAt, key)
	delete(w.retryN, key)
	w.mu.Unlock()
	if run == nil {
		return nil
	}
	select {
	case <-run.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *QueueWorker) WakeTarget(repoID, storageID string) {
	key := repoID + "\x00" + storageID
	w.mu.Lock()
	delete(w.retryAt, key)
	delete(w.retryN, key)
	w.mu.Unlock()
	w.Notify(repoID, storageID)
}

func (w *QueueWorker) TargetActive(repoID, storageID string) bool {
	key := repoID + "\x00" + storageID
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.active[key]
	return ok
}

func (m *RepoManager) notifyQueue(repoID, storageID string) {
	if m.worker != nil {
		m.worker.Notify(repoID, storageID)
	}
}

// processTarget drives one cloud copy toward the latest desired state.
func (w *QueueWorker) processTarget(ctx context.Context, repoID, storageID string) error {
	rm := w.rm
	meta, ok := rm.metaCopy(repoID)
	if !ok {
		return nil
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		qmu := rm.queueLock(repoID)
		qmu.Lock()
		q, err := rm.loadQueueLocked(repoID)
		if err != nil {
			qmu.Unlock()
			return err
		}
		if q.Desired == nil {
			qmu.Unlock()
			return nil
		}
		t := q.Targets[storageID]
		if t == nil {
			qmu.Unlock()
			return nil
		}
		if len(t.Pending) == 0 && t.DesiredRevision == q.Desired.Revision && t.Status == "idle" {
			qmu.Unlock()
			return nil
		}
		t.Status = "uploading"
		t.UpdatedAt = rm.now().UTC()
		if err := rm.saveQueueLocked(q); err != nil {
			qmu.Unlock()
			return err
		}
		// Pick oldest key deterministically.
		var next *QueuedFile
		for i := range t.Pending {
			if next == nil || t.Pending[i].key() < next.key() {
				cp := t.Pending[i]
				next = &cp
			}
		}
		qmu.Unlock()

		if next != nil {
			// Stage if the file disappeared (restart/reconcile).
			staged, err := rm.stageFileForWorker(ctx, meta, storageID, *next)
			if err != nil {
				w.markError(repoID, storageID, err)
				return err
			}
			// Persist digest/size back so crash retries can verify without restaging.
			qmu.Lock()
			if q2, lerr := rm.loadQueueLocked(repoID); lerr == nil {
				if t2 := q2.Targets[storageID]; t2 != nil {
					rm.replacePendingFile(t2, staged)
					t2.UpdatedAt = rm.now().UTC()
					_ = rm.saveQueueLocked(q2)
				}
			}
			qmu.Unlock()
			if err := rm.uploadAndVerify(ctx, meta, storageID, staged); err != nil {
				w.markError(repoID, storageID, err)
				return err
			}
			// Verified: delete per-file cache and remove from pending.
			_ = os.Remove(rm.stagedFilePath(repoID, storageID, staged))
			qmu.Lock()
			q2, lerr := rm.loadQueueLocked(repoID)
			if lerr == nil {
				if t2 := q2.Targets[storageID]; t2 != nil {
					kept := t2.Pending[:0]
					for _, p := range t2.Pending {
						if p.key() != staged.key() {
							kept = append(kept, p)
						}
					}
					t2.Pending = kept
					t2.UpdatedAt = rm.now().UTC()
					_ = rm.saveQueueLocked(q2)
				}
			}
			qmu.Unlock()
			continue
		}

		// No pending files: make sure no newer pending files arrived while we
		// worked, then commit snapshot/state to the cloud copy.
		qmu.Lock()
		q, err = rm.loadQueueLocked(repoID)
		if err != nil {
			qmu.Unlock()
			return err
		}
		t = q.Targets[storageID]
		if t == nil {
			qmu.Unlock()
			return nil
		}
		if len(t.Pending) > 0 {
			qmu.Unlock()
			continue
		}
		if q, err = rm.loadQueueLocked(repoID); err != nil {
			qmu.Unlock()
			return err
		}
		t = q.Targets[storageID]
		if t == nil {
			qmu.Unlock()
			return nil
		}
		desired := q.Desired
		qmu.Unlock()

		if _, err := rm.sm.EnsureWritable(ctx, storageID); err != nil {
			w.markError(repoID, storageID, err)
			return err
		}
		ref := txn.RepoRef{StorageID: storageID, Owner: meta.Owner, Name: meta.Name}
		newState, changed, err := rm.txn.CommitSnapshot(ctx, ref, desired.snapshotWrite(), desired.metaPatch(), -1)
		if err != nil {
			w.markError(repoID, storageID, err)
			return err
		}
		now := rm.now().UTC()
		qmu.Lock()
		q2, lerr := rm.loadQueueLocked(repoID)
		if lerr == nil {
			if t2 := q2.Targets[storageID]; t2 != nil {
				t2.DesiredRevision = desired.Revision
				t2.CommittedGeneration = newState.Generation
				t2.LastSyncedAt = &now
				t2.UpdatedAt = now
				t2.LastError = ""
				t2.Attempts = 0
				if q2.Desired != nil && q2.Desired.Revision == desired.Revision && len(t2.Pending) == 0 && t2.Status != "idle" {
					t2.Status = "idle"
				}
				_ = rm.saveQueueLocked(q2)
			}
		}
		qmu.Unlock()
		if changed {
			rm.emitRepoEvent(repoID, storageID, "synced")
		}
		// Loop to inspect whether desired moved on during commit.
		qmu.Lock()
		q3, _ := rm.loadQueueLocked(repoID)
		done := false
		if q3 != nil && q3.Targets[storageID] != nil {
			t3 := q3.Targets[storageID]
			done = len(t3.Pending) == 0 && q3.Desired != nil && q3.Desired.Revision == desired.Revision && t3.DesiredRevision == desired.Revision && t3.Status == "idle"
		}
		qmu.Unlock()
		if done {
			return nil
		}
		_ = changed
	}
}

func (w *QueueWorker) markError(repoID, storageID string, cause error) {
	if cause == nil {
		return
	}
	w.rm.queueMuMu.Lock()
	_ = repoID
	w.rm.queueMuMu.Unlock()
	qmu := w.rm.queueLock(repoID)
	qmu.Lock()
	defer qmu.Unlock()
	q, err := w.rm.loadQueueLocked(repoID)
	if err != nil {
		return
	}
	if t := q.Targets[storageID]; t != nil {
		t.Status = "error"
		t.LastError = cause.Error()
		t.Attempts++
		t.UpdatedAt = w.rm.now().UTC()
		_ = w.rm.saveQueueLocked(q)
	}
	w.rm.emitRepoEvent(repoID, storageID, "sync_error")
}

func (m *RepoManager) stageFileForWorker(ctx context.Context, meta *LocalRepoMeta, storageID string, qf QueuedFile) (QueuedFile, error) {
	qmu := m.queueLock(meta.RepoID)
	qmu.Lock()
	defer qmu.Unlock()
	return m.stageFileLocked(ctx, meta, storageID, qf)
}

func cloudFileKey(name string, qf QueuedFile) (string, error) {
	switch qf.Kind {
	case "blob":
		return format.BlobKey(name, qf.OID), nil
	case "object":
		return format.ObjectKey(name, qf.OID), nil
	case "tree":
		return format.TreeKey(name, qf.OID), nil
	default:
		return "", fmt.Errorf("unknown queue file kind %q", qf.Kind)
	}
}

func verifyCloudFile(ctx context.Context, b storage.Backend, key, wantDigest string, wantSize int64) error {
	rc, _, err := b.Get(ctx, key)
	if err != nil {
		return err
	}
	defer rc.Close()
	h := sha256.New()
	cw := &countWriter{w: h}
	if _, err := io.Copy(cw, rc); err != nil {
		return err
	}
	if wantSize >= 0 && cw.n != wantSize {
		return fmt.Errorf("verification size mismatch for %s: got %d want %d", key, cw.n, wantSize)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if wantDigest != "" && got != wantDigest {
		return fmt.Errorf("verification digest mismatch for %s", key)
	}
	return nil
}

func retryableUploadErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, storage.ErrUnauthorized) || errors.Is(err, storage.ErrPermanent) || errors.Is(err, storage.ErrUnsupported) {
		return false
	}
	return true
}

func (m *RepoManager) uploadAndVerify(ctx context.Context, meta *LocalRepoMeta, storageID string, qf QueuedFile) error {
	b, err := m.sm.Backend(storageID)
	if err != nil {
		return err
	}
	key, err := cloudFileKey(meta.Name, qf)
	if err != nil {
		return err
	}
	if qf.Digest == "" {
		return fmt.Errorf("queued file %s has no digest", qf.key())
	}
	stagedPath := m.stagedFilePath(meta.RepoID, storageID, qf)
	// If a previous attempt uploaded it but crashed before clearing the queue,
	// read-back verification detects the identical object and avoids re-upload.
	if err := verifyCloudFile(ctx, b, key, qf.Digest, qf.Size); err == nil {
		return nil
	}
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f, err := os.Open(stagedPath)
		if err != nil {
			return err
		}
		_, putErr := b.Put(ctx, key, f, qf.Size, nil)
		_ = f.Close()
		if putErr == nil {
			if verr := verifyCloudFile(ctx, b, key, qf.Digest, qf.Size); verr == nil {
				return nil
			} else {
				lastErr = fmt.Errorf("read-back verification failed for %s: %w", qf.key(), verr)
			}
		} else {
			lastErr = fmt.Errorf("upload %s: %w", qf.key(), putErr)
			if !retryableUploadErr(putErr) {
				return lastErr
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 150 * time.Millisecond):
		}
	}
	return lastErr
}

// WaitForRepoIdle waits until all target queues of a repo have no pending files
// and match the latest desired revision, or ctx expires. Primarily for tests.
func (m *RepoManager) WaitForRepoIdle(ctx context.Context, repoID string) error {
	for {
		qmu := m.queueLock(repoID)
		qmu.Lock()
		q, err := m.loadQueueLocked(repoID)
		qmu.Unlock()
		if err != nil {
			return err
		}
		if q.Desired != nil {
			all := true
			for _, t := range q.Targets {
				if len(t.Pending) > 0 || t.DesiredRevision != q.Desired.Revision || t.Status == "error" || t.Status == "uploading" || t.Status == "queued" {
					all = false
					break
				}
			}
			if all {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			qmu := m.queueLock(repoID)
			qmu.Lock()
			q, _ := m.loadQueueLocked(repoID)
			qmu.Unlock()
			last := ""
			if q != nil {
				for sid, t := range q.Targets {
					if t.LastError != "" {
						last += sid + ": " + t.LastError + "; "
					}
				}
			}
			return fmt.Errorf("repo %s queue not idle: %s (%w)", repoID, strings.TrimSpace(last), ctx.Err())
		case <-time.After(30 * time.Millisecond):
		}
	}
}

var _ = repo.ErrNotFound

// ensureQueueBaselineLocked initializes a queue for a repository discovered
// from cloud storage before its first local mutation. Caller holds the repo
// operation lock and the local Git mirror exists.
func (m *RepoManager) ensureQueueBaselineLocked(ctx context.Context, meta *LocalRepoMeta) error {
	qmu := m.queueLock(meta.RepoID)
	qmu.Lock()
	defer qmu.Unlock()
	q, err := m.loadQueueLocked(meta.RepoID)
	if err != nil {
		return err
	}
	if q.Desired != nil {
		return nil
	}
	desired, err := m.buildDesiredForMeta(ctx, meta, format.ReasonWeb)
	if err != nil {
		return err
	}
	desired.Revision = 1
	q.Desired = desired
	now := m.now().UTC()
	for _, sid := range meta.Connections {
		t := q.target(sid)
		t.Status = "idle"
		t.DesiredRevision = desired.Revision
		t.UpdatedAt = now
		t.LastSyncedAt = &now
		if b, berr := m.sm.Backend(sid); berr == nil {
			if st, _, rerr := txn.ReadState(ctx, b, meta.Name); rerr == nil {
				t.CommittedGeneration = st.Generation
			}
		}
	}
	if err := m.saveRevisionFileLocked(meta.RepoID, desired); err != nil {
		return err
	}
	return m.saveQueueLocked(q)
}

// DebugQueue returns a snapshot of a repo's queue state for diagnostics/tests.
func (m *RepoManager) DebugQueue(repoID string) (*QueueState, error) {
	qmu := m.queueLock(repoID)
	qmu.Lock()
	defer qmu.Unlock()
	return m.loadQueueLocked(repoID)
}
