//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/instance"
	"github.com/HinaChono/GitOL/internal/server"
	"github.com/HinaChono/GitOL/internal/server/auth"
)

const testOwner = "alice"

type testInstance struct {
	t       *testing.T
	name    string
	cfgPath string
	baseURL string
	pat     string
	app     *server.App
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func startInstance(t *testing.T, name string, storageCfg config.StorageConfig, mutate ...func(*config.Config)) *testInstance {
	t.Helper()
	base := t.TempDir()
	addr := freeAddr(t)
	cfgPath := filepath.Join(base, "gitol.toml")
	cfg := config.Default()
	cfg.Server.Bind = addr
	cfg.Server.PublicURL = "http://" + addr
	cfg.Server.DataDir = "./data"
	cfg.Server.DefaultOwner = testOwner
	cfg.Storages = []config.StorageConfig{storageCfg}
	for _, m := range mutate {
		m(cfg)
	}
	if err := config.SaveNew(cfgPath, cfg); err != nil {
		t.Fatalf("%s: save config: %v", name, err)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("%s: load config: %v", name, err)
	}
	paths := instance.NewPaths(loaded.DataDirPath(cfgPath))
	if err := instance.EnsureDirs(paths); err != nil {
		t.Fatalf("%s: ensure dirs: %v", name, err)
	}
	store, err := auth.InitStore(paths.AuthFile, "integration-admin-pw-0001", time.Now)
	if err != nil {
		t.Fatalf("%s: init auth: %v", name, err)
	}
	_, pat, err := store.CreateToken("integration", []auth.Scope{auth.ScopeRead, auth.ScopeWrite})
	if err != nil {
		t.Fatalf("%s: create PAT: %v", name, err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app, err := server.New(server.Options{
		ConfigPath:  cfgPath,
		Config:      loaded,
		ConfigStore: &config.Store{Path: cfgPath},
		Logger:      logger,
		Version:     "0.0.1-integration",
	})
	if err != nil {
		t.Fatalf("%s: server.New: %v", name, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- app.Start(ctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for app.Addr() == "" {
		select {
		case err := <-errCh:
			cancel()
			t.Fatalf("%s: server exited before listening: %v", name, err)
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("%s: timed out waiting for listener", name)
		}
	}
	t.Cleanup(func() {
		cancel()
		_ = app.Close()
		select {
		case <-errCh:
		case <-time.After(5 * time.Second):
		}
	})
	return &testInstance{
		t: t, name: name, cfgPath: cfgPath,
		baseURL: "http://" + app.Addr(), pat: pat, app: app,
	}
}

func (in *testInstance) gitURL(repo string) string {
	host := strings.TrimPrefix(in.baseURL, "http://")
	return fmt.Sprintf("http://%s:%s@%s/%s/%s.git", testOwner, in.pat, host, testOwner, repo)
}

func (in *testInstance) cloneURL(repo string) string {
	return fmt.Sprintf("%s/%s/%s.git", in.baseURL, testOwner, repo)
}

func gitRun(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "credential.helper="}, args...)...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %s: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newGitEnv(t *testing.T, name, email, date string) []string {
	t.Helper()
	home := t.TempDir()
	cfg := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(cfg, []byte("[init]\n\tdefaultBranch = main\n[core]\n\tautocrlf = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GIT_") || strings.HasPrefix(kv, "HOME=") || strings.HasPrefix(kv, "XDG_CONFIG_HOME=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"HOME="+home,
		"GIT_CONFIG_GLOBAL="+cfg,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME="+name, "GIT_AUTHOR_EMAIL="+email,
		"GIT_COMMITTER_NAME="+name, "GIT_COMMITTER_EMAIL="+email,
		"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date,
	)
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, dir, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

func initLocalRepo(t *testing.T, remoteURL, date string) string {
	t.Helper()
	dir := t.TempDir()
	env := newGitEnv(t, "Alice Tester", "alice@example.test", date)
	gitRun(t, dir, env, "init", "-q", "-b", "main")
	writeFile(t, dir, "README.md", "# Integration\n\nfirst line\n")
	writeFile(t, dir, "src/app.txt", "hello\n")
	gitRun(t, dir, env, "add", "-A")
	gitRun(t, dir, env, "commit", "-q", "-m", "chore: initial commit")
	gitRun(t, dir, env, "remote", "add", "origin", remoteURL)
	gitRun(t, dir, env, "push", "-q", "-u", "origin", "main")
	return dir
}

func cloneRepo(t *testing.T, remoteURL, date string) string {
	t.Helper()
	parent := t.TempDir()
	dir := filepath.Join(parent, "repo")
	env := newGitEnv(t, "Bob Tester", "bob@example.test", date)
	gitRun(t, parent, env, "clone", "-q", remoteURL, dir)
	return dir
}

func commitAndPush(t *testing.T, dir, file, content, message, date string) string {
	t.Helper()
	env := newGitEnv(t, "Bob Tester", "bob@example.test", date)
	writeFile(t, dir, file, content)
	gitRun(t, dir, env, "add", "-A")
	gitRun(t, dir, env, "commit", "-q", "-m", message)
	gitRun(t, dir, env, "push", "-q", "origin", "main")
	return gitRun(t, dir, env, "rev-parse", "HEAD")
}

func pullRepo(t *testing.T, dir, date string) {
	t.Helper()
	env := newGitEnv(t, "Alice Tester", "alice@example.test", date)
	gitRun(t, dir, env, "pull", "-q", "--ff-only", "origin", "main")
}

func waitSynced(t *testing.T, in *testInstance, owner, repo string) *server.LocalRepoMeta {
	t.Helper()
	ctx := context.Background()
	meta, err := in.app.RepoManager().Resolve(ctx, owner, repo)
	if err != nil {
		t.Fatalf("%s: resolve %s/%s: %v", in.name, owner, repo, err)
	}
	wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := in.app.RepoManager().WaitForRepoIdle(wctx, meta.RepoID); err != nil {
		t.Fatalf("%s: wait synced %s: %v", in.name, repo, err)
	}
	return meta
}
