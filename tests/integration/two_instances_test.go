//go:build integration

package integration_test

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav/webdavtest"
	"github.com/HinaChono/GitOL/internal/core/txn"
	"github.com/HinaChono/GitOL/internal/server"
)

const davUser = "davuser"
const davPass = "dav-integration-pass-0001"

func initWebDAVManifest(t *testing.T, srv *webdavtest.Server, mode storage.CoordMode) {
	t.Helper()
	raw, err := webdav.New(webdav.Config{URL: srv.URL, Username: davUser, Password: davPass})
	if err != nil {
		t.Fatalf("webdav.New: %v", err)
	}
	if _, err := server.InitManifest(context.Background(), raw, mode, time.Now()); err != nil {
		t.Fatalf("InitManifest(%s): %v", mode, err)
	}
}

func webdavStorageConfig(srv *webdavtest.Server, coord string) config.StorageConfig {
	return config.StorageConfig{
		ID: "dav", Type: "webdav", URL: srv.URL, Username: davUser, Password: davPass, Coordination: coord,
	}
}

func readCloudState(t *testing.T, in *testInstance, storageID, repo string) format.State {
	t.Helper()
	b, err := in.app.StorageManager().Backend(storageID)
	if err != nil {
		t.Fatalf("%s: backend: %v", in.name, err)
	}
	rc, _, err := b.Get(context.Background(), txn.StateKey(repo))
	if err != nil {
		t.Fatalf("%s: get state: %v", in.name, err)
	}
	data, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("%s: read state: %v", in.name, err)
	}
	var st format.State
	if err := format.Unmarshal(data, &st); err != nil {
		t.Fatalf("%s: decode state: %v", in.name, err)
	}
	return st
}

// runTwoInstanceGitFlow creates a repo on instance A, pushes to A, clones and
// pushes from B, then pulls on A - exercising cloud-only coordination.
func runTwoInstanceGitFlow(t *testing.T, a, b *testInstance) {
	t.Helper()
	ctx := context.Background()
	metaA, err := a.app.RepoManager().CreateRepoForSeed(ctx, testOwner, "shared", "shared across instances", "main", format.ObjectFormatSHA1, []string{"dav"})
	if err != nil {
		t.Fatalf("CreateRepo on A: %v", err)
	}

	// Instance B discovers the logical repo from cloud storage only.
	metaB, err := b.app.RepoManager().Resolve(ctx, testOwner, "shared")
	if err != nil || metaB.RepoID != metaA.RepoID {
		t.Fatalf("instance B did not discover repo created on A: %+v err=%v", metaB, err)
	}

	// Push from A and wait for the background per-file queue to commit cloud.
	workA := initLocalRepo(t, a.gitURL("shared"), "2026-12-28T10:00:00Z")
	waitSynced(t, a, testOwner, "shared")
	if st := readCloudState(t, a, "dav", "shared"); st.Generation != 1 || st.Snapshot == nil {
		t.Fatalf("state after push from A: gen=%d snapshot=%v", st.Generation, st.Snapshot)
	}

	// Clone from B (cold local repo) and verify content.
	cloneB := cloneRepo(t, b.gitURL("shared"), "2026-12-28T10:05:00Z")
	if got := readFile(t, cloneB, "README.md"); !strings.Contains(got, "first line") {
		t.Fatalf("clone from B README = %q", got)
	}
	if log := gitRun(t, cloneB, newGitEnv(t, "Alice Tester", "alice@example.test", "2026-12-28T10:06:00Z"), "log", "--format=%s"); log != "chore: initial commit" {
		t.Fatalf("clone B log = %q", log)
	}

	// B pushes a commit; generation advances after background cloud commit.
	shaB := commitAndPush(t, cloneB, "README.md", "# Integration\n\nfirst line\nsecond line from B\n", "feat: add second line from B", "2026-12-28T10:10:00+00:00")
	waitSynced(t, b, testOwner, "shared")
	if st := readCloudState(t, b, "dav", "shared"); st.Generation != 2 {
		t.Fatalf("state after push from B: gen=%d", st.Generation)
	}

	// A refreshes from cloud when Git fetches and pulls B's commit.
	pullRepo(t, workA, "2026-12-28T10:15:00Z")
	if got := readFile(t, workA, "README.md"); !strings.Contains(got, "second line from B") {
		t.Fatalf("A did not receive B's commit: %q", got)
	}
	if head := gitRun(t, workA, newGitEnv(t, "Alice Tester", "alice@example.test", "2026-12-28T10:16:00Z"), "rev-parse", "HEAD"); head != shaB {
		t.Fatalf("A HEAD = %s, want %s", head, shaB)
	}

	// A pushes a follow-up; B fetches it.
	shaA := commitAndPush(t, workA, "src/app.txt", "hello\nupdated on A\n", "fix: update app on A", "2026-12-28T10:20:00+00:00")
	waitSynced(t, a, testOwner, "shared")
	pullRepo(t, cloneB, "2026-12-28T10:25:00Z")
	if head := gitRun(t, cloneB, newGitEnv(t, "Bob Tester", "bob@example.test", "2026-12-28T10:26:00Z"), "rev-parse", "HEAD"); head != shaA {
		t.Fatalf("B HEAD = %s, want %s", head, shaA)
	}
	if st := readCloudState(t, a, "dav", "shared"); st.Generation != 3 {
		t.Fatalf("final generation = %d, want 3", st.Generation)
	}
}

func TestTwoInstancesWebDAVCAS(t *testing.T) {
	srv := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true, AuthUser: davUser, AuthPass: davPass})
	t.Cleanup(srv.Close)
	initWebDAVManifest(t, srv, storage.ModeCAS)

	cfg := webdavStorageConfig(srv, "auto")
	a := startInstance(t, "A", cfg)
	b := startInstance(t, "B", cfg)

	// Both instances probe the storage as full multi-writer with CAS.
	for _, in := range []*testInstance{a, b} {
		mode, err := in.app.StorageManager().EnsureWritable(context.Background(), "dav")
		if err != nil {
			t.Fatalf("%s EnsureWritable: %v", in.name, err)
		}
		if mode != storage.ModeCAS {
			t.Fatalf("%s coordination mode = %s, want cas", in.name, mode)
		}
	}
	runTwoInstanceGitFlow(t, a, b)
}

func TestTwoInstancesWebDAVServerLock(t *testing.T) {
	// No conditional PUT; server-side LOCK provides full multi-writer coordination.
	srv := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: false, ServerLock: true, AuthUser: davUser, AuthPass: davPass})
	t.Cleanup(srv.Close)
	initWebDAVManifest(t, srv, storage.ModeServerLock)

	cfg := webdavStorageConfig(srv, "auto")
	a := startInstance(t, "A", cfg)
	b := startInstance(t, "B", cfg)

	for _, in := range []*testInstance{a, b} {
		mode, err := in.app.StorageManager().EnsureWritable(context.Background(), "dav")
		if err != nil {
			t.Fatalf("%s EnsureWritable: %v", in.name, err)
		}
		if mode != storage.ModeServerLock {
			t.Fatalf("%s coordination mode = %s, want server-lock", in.name, mode)
		}
	}
	runTwoInstanceGitFlow(t, a, b)
}

func TestTwoInstancesWebDAVSingleWriterFallback(t *testing.T) {
	// Neither conditional PUT nor LOCK: probe reports limited tier and only
	// explicit single-writer coordination is accepted.
	srv := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: false, ServerLock: false, AuthUser: davUser, AuthPass: davPass})
	t.Cleanup(srv.Close)
	initWebDAVManifest(t, srv, storage.ModeSingleWriter)

	// Auto coordination must be rejected by the write gate.
	autoInst := startInstance(t, "auto", webdavStorageConfig(srv, "auto"))
	if _, err := autoInst.app.StorageManager().EnsureWritable(context.Background(), "dav"); err == nil {
		t.Fatal("auto coordination on a limited backend should be rejected")
	}

	cfg := webdavStorageConfig(srv, "single-writer")
	a := startInstance(t, "A", cfg)
	b := startInstance(t, "B", cfg)
	runTwoInstanceGitFlow(t, a, b)
}

func TestSHA256RepositoryAcrossInstances(t *testing.T) {
	srv := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true, AuthUser: davUser, AuthPass: davPass})
	t.Cleanup(srv.Close)
	initWebDAVManifest(t, srv, storage.ModeCAS)

	cfg := webdavStorageConfig(srv, "auto")
	a := startInstance(t, "A", cfg)
	b := startInstance(t, "B", cfg)
	ctx := context.Background()
	if _, err := a.app.RepoManager().CreateRepoForSeed(ctx, testOwner, "sha256repo", "sha256 object format", "main", format.ObjectFormatSHA256, []string{"dav"}); err != nil {
		t.Fatalf("CreateRepo sha256: %v", err)
	}

	// Push a SHA-256 repository with real git.
	dir := t.TempDir()
	env := newGitEnv(t, "Alice Tester", "alice@example.test", "2026-12-28T11:00:00Z")
	gitRun(t, dir, env, "init", "-q", "--object-format=sha256", "-b", "main")
	writeFile(t, dir, "README.md", "# SHA-256 repo\n")
	gitRun(t, dir, env, "add", "-A")
	gitRun(t, dir, env, "commit", "-q", "-m", "chore: sha256 commit")
	gitRun(t, dir, env, "remote", "add", "origin", a.gitURL("sha256repo"))
	gitRun(t, dir, env, "push", "-q", "-u", "origin", "main")
	waitSynced(t, a, testOwner, "sha256repo")

	clone := cloneRepo(t, b.gitURL("sha256repo"), "2026-12-28T11:05:00Z")
	if gotFormat := gitRun(t, clone, newGitEnv(t, "Bob Tester", "bob@example.test", "2026-12-28T11:06:00Z"), "rev-parse", "--show-object-format"); gotFormat != "sha256" {
		t.Fatalf("clone object format = %q, want sha256", gotFormat)
	}
	if log := gitRun(t, clone, newGitEnv(t, "Bob Tester", "bob@example.test", "2026-12-28T11:07:00Z"), "log", "--format=%s"); log != "chore: sha256 commit" {
		t.Fatalf("clone log = %q", log)
	}
	st := readCloudState(t, b, "dav", "sha256repo")
	if st.ObjectFormat != formatSHA256Const {
		t.Fatalf("state object format = %q", st.ObjectFormat)
	}
}

const formatSHA256Const = "sha256"
