//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"

	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav/webdavtest"
	"github.com/HinaChono/GitOL/internal/core/txn"
)

// runWebDAVDeleteRecreate exercises repository deletion and name reuse over a
// real webdavtest server, including collection-marker cleanup after crashes.
func runWebDAVDeleteRecreate(t *testing.T, srvOpts webdavtest.Options, manifestMode storage.CoordMode, coordination string) *testInstance {
	t.Helper()
	srv := webdavtest.NewServer(srvOpts)
	t.Cleanup(srv.Close)
	initWebDAVManifest(t, srv, manifestMode)
	in := startInstance(t, "dav", webdavStorageConfig(srv, coordination))
	ctx := context.Background()
	meta, err := in.app.RepoManager().CreateRepoForSeed(ctx, testOwner, "reuse", "delete and recreate", "main", "sha1", []string{"dav"})
	if err != nil {
		t.Fatalf("CreateRepo(reuse): %v", err)
	}
	// Push real data so flat objects, snapshots and WebDAV collections exist.
	initLocalRepo(t, in.gitURL("reuse"), "2026-12-28T13:00:00Z")
	waitSynced(t, in, testOwner, "reuse")
	if st := readCloudState(t, in, "dav", "reuse"); st.Generation != 1 {
		t.Fatalf("generation after push = %d, want 1", st.Generation)
	}

	if err := in.app.RepoManager().DeleteRepo(ctx, meta.RepoID); err != nil {
		t.Fatalf("DeleteRepo in %s mode failed: %v", manifestMode, err)
	}
	if _, _, err := txn.ReadState(ctx, mustBackend(t, in, "dav"), "reuse"); !errors.Is(err, txn.ErrRepoNotFound) {
		t.Fatalf("state after delete err = %v, want ErrRepoNotFound", err)
	}

	// The same name must be immediately reusable (WebDAV MKCOL collection removed).
	if _, err := in.app.RepoManager().CreateRepoForSeed(ctx, testOwner, "reuse", "recreated", "main", "sha1", []string{"dav"}); err != nil {
		t.Fatalf("CreateRepo after delete in %s mode: %v", manifestMode, err)
	}
	// A real push to the recreated repository also succeeds.
	initLocalRepo(t, in.gitURL("reuse"), "2026-12-28T13:10:00Z")
	waitSynced(t, in, testOwner, "reuse")
	if st := readCloudState(t, in, "dav", "reuse"); st.Generation != 1 || st.Description != "recreated" {
		t.Fatalf("recreated state = gen %d desc %q", st.Generation, st.Description)
	}

	// Crash residue: an MKCOL-claimed collection with no state.json must be
	// removable through explicit cleanup, after which the name is reusable.
	backend := mustBackend(t, in, "dav")
	if err := backend.MkdirExclusive(ctx, "repos/ghost"); err != nil {
		t.Fatalf("MkdirExclusive(ghost): %v", err)
	}
	ghostRef := txn.RepoRef{StorageID: "dav", Owner: testOwner, Name: "ghost"}
	if err := in.app.TxnManager().CleanupRepoPrefix(ctx, ghostRef, backend); err != nil {
		t.Fatalf("CleanupRepoPrefix(collection-only ghost): %v", err)
	}
	if _, err := in.app.RepoManager().CreateRepoForSeed(ctx, testOwner, "ghost", "", "main", "sha1", []string{"dav"}); err != nil {
		t.Fatalf("CreateRepo(ghost) after cleanup: %v", err)
	}
	return in
}

func mustBackend(t *testing.T, in *testInstance, storageID string) storage.Backend {
	t.Helper()
	b, err := in.app.StorageManager().Backend(storageID)
	if err != nil {
		t.Fatalf("backend %s: %v", storageID, err)
	}
	return b
}

func TestWebDAVServerLockDeleteRecreateAndCleanup(t *testing.T) {
	runWebDAVDeleteRecreate(t,
		webdavtest.Options{BasePath: "/dav", ConditionalPut: false, ServerLock: true, AuthUser: davUser, AuthPass: davPass},
		storage.ModeServerLock, "auto")
}

func TestWebDAVSingleWriterDeleteRecreateAndCleanup(t *testing.T) {
	runWebDAVDeleteRecreate(t,
		webdavtest.Options{BasePath: "/dav", ConditionalPut: false, ServerLock: false, AuthUser: davUser, AuthPass: davPass},
		storage.ModeSingleWriter, "single-writer")
}

func TestWebDAVCASDeleteRecreate(t *testing.T) {
	runWebDAVDeleteRecreate(t,
		webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true, AuthUser: davUser, AuthPass: davPass},
		storage.ModeCAS, "auto")
}
