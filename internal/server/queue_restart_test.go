package server_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/mem"
	"github.com/HinaChono/GitOL/internal/core/txn"
	"github.com/HinaChono/GitOL/internal/instance"
	"github.com/HinaChono/GitOL/internal/server"
	"github.com/HinaChono/GitOL/internal/server/auth"
)

const restartAdminPW = "restart-admin-pw-0001"

func TestQueuedPushPersistsStagedFilesAcrossRestart(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	cfgPath := filepath.Join(base, "gitol.toml")
	dataDir := filepath.Join(base, "data")
	cfg := config.Default()
	cfg.Server.DataDir = "./data"
	cfg.Server.PublicURL = "http://example.test"
	cfg.Storages = []config.StorageConfig{{ID: "mem", Type: "webdav", URL: "http://127.0.0.1:1/dav", Coordination: "auto"}}
	if err := config.SaveNew(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	paths := instance.NewPaths(dataDir)
	if err := instance.EnsureDirs(paths); err != nil {
		t.Fatal(err)
	}
	store, err := auth.InitStore(paths.AuthFile, restartAdminPW, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	_, pat, err := store.CreateToken("rw", []auth.Scope{auth.ScopeRead, auth.ScopeWrite})
	if err != nil {
		t.Fatal(err)
	}
	var failUploads atomic.Bool
	failUploads.Store(true)
	shared := mem.New(mem.Options{ConditionalPut: true, ReadAfterWrite: true})
	shared.FailHook = func(op, key string) error {
		if op == "put" && failUploads.Load() && strings.HasPrefix(key, "repos/") &&
			(strings.Contains(key, "/blobs/") || strings.Contains(key, "/objects/") || strings.Contains(key, "/trees/")) {
			return fmt.Errorf("%w: injected offline cloud", storage.ErrTransient)
		}
		return nil
	}
	if _, err := server.InitManifest(ctx, shared, storage.ModeCAS, time.Now()); err != nil {
		t.Fatal(err)
	}
	factory := func(context.Context, config.ResolvedStorage) (storage.Backend, error) { return shared, nil }

	newApp := func() (*server.App, *httptest.Server) {
		loaded, err := config.Load(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		app, err := server.New(server.Options{
			ConfigPath: cfgPath, Config: loaded, ConfigStore: &config.Store{Path: cfgPath},
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "0.0.1-test",
			StorageBackendFactory: factory,
		})
		if err != nil {
			t.Fatal(err)
		}
		return app, httptest.NewServer(app.Handler())
	}

	app1, http1 := newApp()
	meta, err := app1.RepoManager().CreateRepoForSeed(ctx, "alice", "queued", "restart test", "main", "sha1", []string{"mem"})
	if err != nil {
		t.Fatal(err)
	}

	// Create a real commit and push while cloud uploads are failing.
	work := filepath.Join(base, "work")
	gitEnv := []string{"HOME=" + filepath.Join(base, "git-home"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "credential.helper="}, args...)...)
		cmd.Dir = work
		cmd.Env = append([]string{}, os.Environ()...)
		cmd.Env = append(cmd.Env, gitEnv...)
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			t.Fatalf("git %v: %v\n%s\n%s", args, err, out.String(), errb.String())
		}
		return strings.TrimSpace(out.String())
	}
	os.MkdirAll(work, 0o700)
	os.MkdirAll(filepath.Join(base, "git-home"), 0o700)
	runGit("init", "-q", "-b", "main")
	runGit("config", "user.name", "Tester")
	runGit("config", "user.email", "t@example.test")
	os.WriteFile(filepath.Join(work, "README.md"), []byte("# Restart\n\nqueued content\n"), 0o600)
	runGit("add", ".")
	runGit("commit", "-qm", "queued commit")
	host := strings.TrimPrefix(http1.URL, "http://")
	runGit("remote", "add", "origin", fmt.Sprintf("http://alice:%s@%s/alice/queued.git", pat, host))
	runGit("push", "-q", "-u", "origin", "main")
	commit := runGit("rev-parse", "HEAD")

	// Push is accepted locally; staged files and queue persist while uploads fail.
	q1, err := app1.RepoManager().DebugQueue(meta.RepoID)
	if err != nil || q1.Targets["mem"] == nil || len(q1.Targets["mem"].Pending) == 0 {
		t.Fatalf("queue after push = %+v err=%v", q1, err)
	}
	stagingDir := filepath.Join(dataDir, "queue", meta.RepoID, "staging", "mem")
	entries, err := os.ReadDir(stagingDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("staged files missing before restart: %v entries=%d", err, len(entries))
	}
	cloudState, _, err := txn.ReadState(ctx, shared, "queued")
	if err != nil || cloudState.Generation != 0 {
		t.Fatalf("cloud state should still be empty while offline: %+v err=%v", cloudState, err)
	}

	// Simulate full process restart: stop app 1 (queue canceled mid-retry), start app 2
	// with the same data directory and now-healthy cloud.
	http1.Close()
	if err := app1.Close(); err != nil {
		t.Fatal(err)
	}
	failUploads.Store(false)
	app2, http2 := newApp()
	defer http2.Close()
	defer app2.Close()

	wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := app2.RepoManager().WaitForRepoIdle(wctx, meta.RepoID); err != nil {
		t.Fatalf("queue did not resume after restart: %v", err)
	}
	st, _, err := txn.ReadState(ctx, shared, "queued")
	if err != nil || st.Generation != 1 || st.Snapshot == nil {
		t.Fatalf("cloud state after resume = %+v err=%v", st, err)
	}
	snap, err := txn.LoadSnapshot(ctx, shared, "queued", *st.Snapshot)
	if err != nil || snap.Refs["refs/heads/main"] != commit {
		t.Fatalf("snapshot after resume = %+v err=%v", snap, err)
	}
	// Cloud copy must contain the expected flat files and the staged cache is empty.
	objs, err := storage.ListAll(ctx, shared, "repos/queued/")
	if err != nil {
		t.Fatal(err)
	}
	var hasBlob, hasTree, hasObject, hasSnapshot bool
	for _, o := range objs {
		if strings.Contains(o.Key, "/blobs/") {
			hasBlob = true
		}
		if strings.Contains(o.Key, "/trees/") {
			hasTree = true
		}
		if strings.Contains(o.Key, "/objects/") {
			hasObject = true
		}
		if strings.Contains(o.Key, "/snapshots/") {
			hasSnapshot = true
		}
	}
	if !hasBlob || !hasTree || !hasObject || !hasSnapshot {
		t.Fatalf("cloud layout blob=%v tree=%v object=%v snapshot=%v keys=%v", hasBlob, hasTree, hasObject, hasSnapshot, objs)
	}
	entries, _ = os.ReadDir(stagingDir)
	if len(entries) != 0 {
		t.Fatalf("staging cache not cleaned after verified resume: %v", entries)
	}
	// Fresh clone served by app 2 sees the queued commit content.
	clone := filepath.Join(base, "clone")
	cmd := exec.Command("git", "-c", "credential.helper=", "clone", "-q", fmt.Sprintf("http://alice:%s@%s/alice/queued.git", pat, strings.TrimPrefix(http2.URL, "http://")), clone)
	cmd.Env = append(os.Environ(), gitEnv...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clone after resume: %v\n%s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(clone, "README.md"))
	if err != nil || !strings.Contains(string(data), "queued content") {
		t.Fatalf("clone README = %q err=%v", data, err)
	}
}
