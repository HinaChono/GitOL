package txn_test

import (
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

// recreateRaceBackend injects objects written by a concurrent recreate right
// after state.json is deleted, before the delete transaction finishes cleanup.
type recreateRaceBackend struct {
	*mem.Backend
	mu       sync.Mutex
	fired    bool
	injected bool
}

func (r *recreateRaceBackend) Delete(ctx context.Context, key string) error {
	err := r.Backend.Delete(ctx, key)
	if err != nil || key != txn.StateKey("demo") {
		return err
	}
	r.mu.Lock()
	if r.fired {
		r.mu.Unlock()
		return nil
	}
	r.fired = true
	r.mu.Unlock()
	for key, val := range map[string]string{
		"repos/demo/objects/eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee": "new object",
		txn.StateKey("demo"): `{"schema":"gitol.state","new":true}`,
	} {
		if _, perr := r.Put(ctx, key, strings.NewReader(val), int64(len(val)), nil); perr != nil {
			return perr
		}
	}
	r.mu.Lock()
	r.injected = true
	r.mu.Unlock()
	return nil
}

func TestDeleteRepoDoesNotDeleteObjectsOfConcurrentRecreate(t *testing.T) {
	ctx := context.Background()
	clk := newClock(baseTime)
	inner := mem.New(mem.DefaultOptions())
	b := &recreateRaceBackend{Backend: inner}
	m := txn.NewManager(txn.ManagerOptions{
		Store: &testStore{b: b, mode: storage.ModeCAS}, InstanceID: "inst_test", Now: clk.Now,
		LeaseTTL: 60 * time.Second, WaitLease: 50 * time.Millisecond, PollInterval: 5 * time.Millisecond, CreatePollMax: 60 * time.Millisecond,
	})
	ref := txn.RepoRef{StorageID: "s3", Owner: "alice", Name: "demo"}
	if _, err := m.CreateRepo(ctx, "s3", txn.CreateRepoParams{RepoID: "abcdabcdabcdabcd", Owner: "alice", Name: "demo", Description: "old repo"}); err != nil {
		t.Fatalf("CreateRepo: %v", err)
	}
	oldObject := format.ObjectKey("demo", oid('a'))
	if _, err := inner.Put(ctx, oldObject, strings.NewReader("old"), 3, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteRepo(ctx, ref, 0); err != nil {
		t.Fatalf("DeleteRepo: %v", err)
	}
	b.mu.Lock()
	injected := b.injected
	b.mu.Unlock()
	if !injected {
		t.Fatal("test hook did not inject recreating objects")
	}
	for _, key := range []string{"repos/demo/objects/eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", txn.StateKey("demo")} {
		if _, err := inner.Stat(ctx, key); err != nil {
			t.Fatalf("recreated object %s was deleted by the old delete transaction: %v", key, err)
		}
	}
	if _, err := inner.Stat(ctx, oldObject); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("old object should have been removed, stat err = %v", err)
	}
}
