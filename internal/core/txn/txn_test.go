package txn_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/mem"
	"github.com/HinaChono/GitOL/internal/core/txn"
)

type testStore struct {
	b       storage.Backend
	mode    storage.CoordMode
	gateErr error
}

func (s *testStore) Backend(id string) (storage.Backend, error) {
	if s.b == nil {
		return nil, errors.New("no backend")
	}
	return s.b, nil
}
func (s *testStore) EnsureWritable(ctx context.Context, id string) (storage.CoordMode, error) {
	if s.gateErr != nil {
		return "", s.gateErr
	}
	return s.mode, nil
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock(t time.Time) *testClock { return &testClock{t: t} }
func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

var baseTime = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

func newMgr(t *testing.T, b *mem.Backend, mode storage.CoordMode, clk *testClock, mutate func(*txn.ManagerOptions)) *txn.Manager {
	t.Helper()
	opts := txn.ManagerOptions{
		Store: &testStore{b: b, mode: mode}, InstanceID: "inst_test", Now: clk.Now,
		LeaseTTL: 60 * time.Second, WaitLease: 50 * time.Millisecond, PollInterval: 5 * time.Millisecond, CreatePollMax: 60 * time.Millisecond,
	}
	if mutate != nil {
		mutate(&opts)
	}
	return txn.NewManager(opts)
}

func makeRepo(t *testing.T, m *txn.Manager, clk *testClock, name string) txn.RepoRef {
	t.Helper()
	ref := txn.RepoRef{StorageID: "s3", Owner: "alice", Name: name}
	if _, err := m.CreateRepo(context.Background(), "s3", txn.CreateRepoParams{
		RepoID: "abcdabcdabcdabcd", Owner: "alice", Name: name, Description: "test repo",
	}); err != nil {
		t.Fatalf("CreateRepo(%s): %v", name, err)
	}
	_ = clk
	return ref
}

func oid(c byte) string { return strings.Repeat(string(c), 40) }

func TestCreateRepoV2AndMetadata(t *testing.T) {
	ctx := context.Background()
	clk := newClock(baseTime)
	b := mem.New(mem.DefaultOptions())
	m := newMgr(t, b, storage.ModeCAS, clk, nil)
	ref := makeRepo(t, m, clk, "demo")
	st, etag, err := txn.ReadState(ctx, b, "demo")
	if err != nil || etag == "" || st.RepoID != "abcdabcdabcdabcd" || st.Owner != "alice" || st.Generation != 0 || st.Snapshot != nil {
		t.Fatalf("state = %+v etag=%q err=%v", st, etag, err)
	}
	if _, err := m.CreateRepo(ctx, "s3", txn.CreateRepoParams{RepoID: "abcdabcdabcdabcd", Owner: "alice", Name: "demo"}); !errors.Is(err, txn.ErrRepoExists) {
		t.Fatalf("duplicate create err = %v", err)
	}
	// Metadata-only update commits owner/description without bumping generation.
	owner := "team-a"
	desc := "new description"
	ns, changed, err := m.CommitSnapshot(ctx, ref, txn.SnapshotWrite{Refs: map[string]string{}, Reason: format.ReasonWeb}, txn.MetaPatch{Owner: &owner, Description: &desc}, 0)
	if err != nil || !changed || ns.Owner != "team-a" || ns.Description != "new description" || ns.Generation != 0 {
		t.Fatalf("meta commit = %+v changed=%v err=%v", ns, changed, err)
	}
	// Same content + meta is a no-op.
	_, changed, err = m.CommitSnapshot(ctx, ref, txn.SnapshotWrite{Refs: map[string]string{}, Reason: format.ReasonWeb}, txn.MetaPatch{Owner: &owner, Description: &desc}, 0)
	if err != nil || changed {
		t.Fatalf("noop commit changed=%v err=%v", changed, err)
	}
}

func TestCommitSnapshotFlatObjectsAndGC(t *testing.T) {
	ctx := context.Background()
	clk := newClock(baseTime)
	b := mem.New(mem.Options{ConditionalPut: true, ReadAfterWrite: true, Now: clk.Now})
	m := newMgr(t, b, storage.ModeCAS, clk, func(o *txn.ManagerOptions) {
		o.RetentionKeep = 1
		o.RetentionAge = time.Nanosecond
		o.GracePeriod = time.Hour
	})
	ref := makeRepo(t, m, clk, "demo")
	put := func(key, data string) {
		t.Helper()
		if _, err := b.Put(ctx, key, strings.NewReader(data), int64(len(data)), nil); err != nil {
			t.Fatalf("put %s: %v", key, err)
		}
	}
	w1 := txn.SnapshotWrite{
		Refs: map[string]string{"refs/heads/main": oid('a')}, RefCommits: map[string]string{"refs/heads/main": oid('a')},
		CommitTrees: map[string]string{oid('a'): oid('b')},
		Objects:     []format.ObjectRef{{OID: oid('a'), Type: "commit", Size: 10}, {OID: oid('b'), Type: "tree", Size: 20}},
		Blobs:       []format.BlobRef{{OID: oid('c'), Size: 30}}, Reason: format.ReasonPush, Writer: "inst_test",
	}
	put(format.ObjectKey("demo", oid('a')), "a")
	put(format.ObjectKey("demo", oid('b')), "b")
	put(format.BlobKey("demo", oid('c')), "c")
	put(format.TreeKey("demo", oid('b')), "{}")
	put(format.SnapshotKey("demo", "snapshots/000099-aaaaaaaa.json"), "orphan")
	put(format.BlobKey("demo", oid('d')), "orphan blob")
	st1, changed, err := m.CommitSnapshot(ctx, ref, w1, txn.MetaPatch{}, 0)
	if err != nil || !changed || st1.Generation != 1 || st1.Snapshot == nil {
		t.Fatalf("commit1 = %+v changed=%v err=%v", st1, changed, err)
	}
	snap1, err := txn.LoadSnapshot(ctx, b, "demo", *st1.Snapshot)
	if err != nil || len(snap1.Objects) != 2 || len(snap1.Blobs) != 1 || snap1.Refs["refs/heads/main"] != oid('a') {
		t.Fatalf("snap1 = %+v err=%v", snap1, err)
	}
	clk.Add(2 * time.Hour)
	// Second commit references only new objects; gen1 falls out of keep=1.
	put(format.ObjectKey("demo", oid('5')), "e")
	put(format.BlobKey("demo", oid('6')), "f")
	put(format.TreeKey("demo", oid('5')), "{}")
	w2 := txn.SnapshotWrite{
		Refs: map[string]string{"refs/heads/main": oid('7')}, RefCommits: map[string]string{"refs/heads/main": oid('7')},
		CommitTrees: map[string]string{oid('7'): oid('5')},
		Objects:     []format.ObjectRef{{OID: oid('7'), Type: "commit", Size: 11}, {OID: oid('5'), Type: "tree", Size: 21}},
		Blobs:       []format.BlobRef{{OID: oid('6'), Size: 31}}, Reason: format.ReasonPush,
	}
	put(format.ObjectKey("demo", oid('7')), "g")
	put(format.TreeKey("demo", oid('5')), "{}")
	st2, changed, err := m.CommitSnapshot(ctx, ref, w2, txn.MetaPatch{}, 0)
	if err != nil || !changed || st2.Generation != 2 {
		t.Fatalf("commit2 = %+v changed=%v err=%v", st2, changed, err)
	}
	clk.Add(2 * time.Hour)
	// Make gen2 recent relative to GC now? Retention keeps newest; set snapshot created at old time not relevant.
	res, err := m.GC(ctx, ref, 0)
	if err != nil {
		t.Fatalf("GC: %v", err)
	}
	if res.RetainedSnapshots != 1 || res.RemovedChainSnapshots != 1 || res.RemovedOrphanSnapshot != 1 {
		t.Fatalf("GC result = %+v", res)
	}
	for _, key := range []string{format.ObjectKey("demo", oid('a')), format.BlobKey("demo", oid('c')), format.TreeKey("demo", oid('b')), format.BlobKey("demo", oid('d'))} {
		if _, err := b.Stat(ctx, key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("unreferenced %s still present, err=%v", key, err)
		}
	}
	for _, key := range []string{format.ObjectKey("demo", oid('7')), format.BlobKey("demo", oid('6')), format.TreeKey("demo", oid('5'))} {
		if _, err := b.Stat(ctx, key); err != nil {
			t.Fatalf("referenced %s removed: %v", key, err)
		}
	}
	if _, err := b.Stat(ctx, format.SnapshotKey("demo", "snapshots/000099-aaaaaaaa.json")); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("orphan snapshot should be gone, err=%v", err)
	}
}

func TestBeginWriteBusyAndDelete(t *testing.T) {
	ctx := context.Background()
	clk := newClock(baseTime)
	b := mem.New(mem.DefaultOptions())
	m := newMgr(t, b, storage.ModeCAS, clk, nil)
	ref := makeRepo(t, m, clk, "demo")
	tx, err := m.BeginWrite(ctx, ref, "push", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.BeginWrite(ctx, ref, "push", 0); !errors.Is(err, txn.ErrRepoBusy) {
		t.Fatalf("second writer err = %v", err)
	}
	if err := tx.Abort(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Put(ctx, format.BlobKey("demo", oid('a')), bytes.NewReader([]byte("blob")), 4, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteRepo(ctx, ref, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := txn.ReadState(ctx, b, "demo"); !errors.Is(err, txn.ErrRepoNotFound) {
		t.Fatalf("state after delete err=%v", err)
	}
	if _, err := b.Stat(ctx, format.BlobKey("demo", oid('a'))); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("blob after delete err=%v", err)
	}
}
