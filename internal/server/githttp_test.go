package server_test

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav/webdavtest"
	"github.com/HinaChono/GitOL/internal/core/txn"
	"github.com/HinaChono/GitOL/internal/instance"
	"github.com/HinaChono/GitOL/internal/server"
	"github.com/HinaChono/GitOL/internal/server/auth"
)

const testAdminPW = "gitol-admin-pw-0001"

type gitFixture struct {
	t        *testing.T
	ctx      context.Context
	base     string
	srv      *webdavtest.Server
	app      *server.App
	http     *httptest.Server
	host     string
	store    *auth.Store
	rwPAT    string
	roPAT    string
	gitHome  string
	fault    *faultBackend
	reporter *slog.Logger
}

// faultBackend wraps a Backend to inject a single state.json commit failure.
type faultBackend struct {
	storage.Backend
	mu           sync.Mutex
	failCommit   bool
	failUpload   bool
	uploadFailed atomic.Int32
	failed       atomic.Int32
}

func (f *faultBackend) SetUploadFailure(v bool) {
	f.mu.Lock()
	f.failUpload = v
	f.mu.Unlock()
}

func (f *faultBackend) ArmCommitFailure() {
	f.mu.Lock()
	f.failCommit = true
	f.mu.Unlock()
}

func (f *faultBackend) Put(ctx context.Context, key string, r io.Reader, size int64, pre *storage.Precondition) (storage.ObjectInfo, error) {
	if strings.HasPrefix(key, "repos/") && (strings.Contains(key, "/blobs/") || strings.Contains(key, "/objects/") || strings.Contains(key, "/trees/")) {
		f.mu.Lock()
		fail := f.failUpload
		f.mu.Unlock()
		if fail {
			f.uploadFailed.Add(1)
			return storage.ObjectInfo{}, fmt.Errorf("%w: injected upload failure", storage.ErrTransient)
		}
	}
	if strings.HasSuffix(key, "/state.json") {
		data, err := io.ReadAll(r)
		if err != nil {
			return storage.ObjectInfo{}, err
		}
		var probe struct {
			Lock json.RawMessage `json:"lock"`
		}
		armed := false
		if json.Unmarshal(data, &probe) == nil && string(probe.Lock) == "null" {
			f.mu.Lock()
			if f.failCommit {
				f.failCommit = false
				armed = true
			}
			f.mu.Unlock()
		}
		if armed {
			f.failed.Add(1)
			return storage.ObjectInfo{}, fmt.Errorf("%w: injected cloud commit failure", storage.ErrTransient)
		}
		r = bytes.NewReader(data)
		if size >= 0 {
			size = int64(len(data))
		}
	}
	return f.Backend.Put(ctx, key, r, size, pre)
}

func newGitFixture(t *testing.T, srvOpts webdavtest.Options, withFault bool) *gitFixture {
	t.Helper()
	ctx := context.Background()
	base := t.TempDir()
	srv := webdavtest.NewServer(srvOpts)
	f := &gitFixture{t: t, ctx: ctx, base: base, srv: srv, gitHome: filepath.Join(base, "git-home"), reporter: slog.New(slog.NewTextHandler(io.Discard, nil))}
	_ = f.reporter
	// Initialize manifest on the storage root first (owner alice).
	rawBackend, err := webdav.New(webdav.Config{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	claimMode := storage.ModeCAS
	if !srvOpts.ConditionalPut {
		claimMode = storage.ModeServerLock
	}
	if _, err := server.InitManifest(ctx, rawBackend, claimMode, time.Now()); err != nil {
		t.Fatalf("InitManifest: %v", err)
	}
	cfgPath := filepath.Join(base, "gitol.toml")
	cfg := config.Default()
	cfg.Server.DataDir = "./data"
	cfg.Server.PublicURL = "http://example.test"
	cfg.Storages = []config.StorageConfig{{ID: "dav", Type: "webdav", URL: srv.URL, Coordination: "auto"}}
	if err := config.SaveNew(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := loaded.DataDirPath(cfgPath)
	paths := instance.NewPaths(dataDir)
	if err := instance.EnsureDirs(paths); err != nil {
		t.Fatal(err)
	}
	store, err := auth.InitStore(paths.AuthFile, testAdminPW, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	_, rw, err := store.CreateToken("rw", []auth.Scope{auth.ScopeRead, auth.ScopeWrite})
	if err != nil {
		t.Fatal(err)
	}
	_, ro, err := store.CreateToken("ro", []auth.Scope{auth.ScopeRead})
	if err != nil {
		t.Fatal(err)
	}
	f.store, f.rwPAT, f.roPAT = store, rw, ro

	opts := server.Options{ConfigPath: cfgPath, Config: loaded, ConfigStore: &config.Store{Path: cfgPath}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "0.0.1-test"}
	if withFault {
		opts.StorageBackendFactory = func(ctx context.Context, rs config.ResolvedStorage) (storage.Backend, error) {
			b, err := webdav.New(webdav.Config{URL: rs.URL, Username: rs.Username, Password: rs.Password, CACert: rs.CACert})
			if err != nil {
				return nil, err
			}
			f.fault = &faultBackend{Backend: b}
			return f.fault, nil
		}
	}
	app, err := server.New(opts)
	if err != nil {
		srv.Close()
		t.Fatalf("server.New: %v", err)
	}
	f.app = app
	f.http = httptest.NewServer(app.Handler())
	f.host = strings.TrimPrefix(f.http.URL, "http://")
	t.Cleanup(func() {
		f.http.Close()
		_ = app.Close()
		srv.Close()
	})
	return f
}

func (f *gitFixture) createRepo(name, objectFormat string) {
	f.t.Helper()
	res := rawJSON(f.t, "POST", f.http.URL+"/api/v1/repos", map[string]any{
		"storages": []string{"dav"}, "owner": "alice", "name": name, "object_format": objectFormat,
	}, map[string]string{"Authorization": "Bearer " + f.rwPAT})
	if res.Status != 201 {
		f.t.Fatalf("CreateRepo(%s) via API => %d %s", name, res.Status, res.Body)
	}
}

func (f *gitFixture) waitSynced(name string) {
	f.t.Helper()
	meta, err := f.app.RepoManager().Resolve(f.ctx, "alice", name)
	if err != nil {
		f.t.Fatalf("resolve %s: %v", name, err)
	}
	ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	defer cancel()
	if err := f.app.RepoManager().WaitForRepoIdle(ctx, meta.RepoID); err != nil {
		f.t.Fatalf("wait synced %s: %v", name, err)
	}
}

func (f *gitFixture) cloneURL(repo, pat string) string {
	return fmt.Sprintf("http://alice:%s@%s/alice/%s.git", pat, f.host, repo)
}

func (f *gitFixture) git(dir string, args ...string) (string, string, error) {
	f.t.Helper()
	full := append([]string{"-c", "credential.helper="}, args...)
	cmd := exec.CommandContext(f.ctx, "git", full...)
	cmd.Dir = dir
	env := []string{}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "HOME=") || strings.HasPrefix(kv, "GIT_") || strings.HasPrefix(kv, "XDG_CONFIG_HOME=") {
			continue
		}
		env = append(env, kv)
	}
	os.MkdirAll(f.gitHome, 0o700)
	env = append(env, "HOME="+f.gitHome, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "LC_ALL=C")
	cmd.Env = env
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

func (f *gitFixture) mustGit(dir string, args ...string) string {
	f.t.Helper()
	out, errOut, err := f.git(dir, args...)
	if err != nil {
		f.t.Fatalf("git %v in %s failed: %v\nstdout: %s\nstderr: %s", args, dir, err, out, errOut)
	}
	return strings.TrimSpace(out)
}

func (f *gitFixture) initWork(name string) string {
	f.t.Helper()
	dir := filepath.Join(f.base, name)
	f.mustGit(f.base, "init", "--quiet", "--initial-branch=main", dir)
	f.mustGit(dir, "config", "user.name", "Tester")
	f.mustGit(dir, "config", "user.email", "tester@example.test")
	return dir
}

func writeRepoFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *gitFixture) commitFile(dir, rel, content, msg string) string {
	f.t.Helper()
	writeRepoFile(f.t, dir, rel, content)
	f.mustGit(dir, "add", ".")
	f.mustGit(dir, "commit", "-q", "-m", msg)
	return f.mustGit(dir, "rev-parse", "HEAD")
}

func TestGitSmartHTTPClonePushFetchCAS(t *testing.T) {
	f := newGitFixture(t, webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true}, false)
	f.createRepo("demo", "sha1")
	url := f.cloneURL("demo", f.rwPAT)

	// Clone empty repo
	w1 := filepath.Join(f.base, "w1")
	f.mustGit(f.base, "clone", "-q", url, w1)
	f.mustGit(w1, "config", "user.name", "Tester")
	f.mustGit(w1, "config", "user.email", "tester@example.test")
	// First commit + branch + annotated tag
	c1 := f.commitFile(w1, "README.md", "# Hello\n", "initial commit")
	writeRepoFile(t, w1, "dir/file.txt", "hello\n")
	f.mustGit(w1, "add", ".")
	f.mustGit(w1, "commit", "-q", "-m", "add dir file")
	c2 := f.mustGit(w1, "rev-parse", "HEAD")
	f.mustGit(w1, "checkout", "-q", "-b", "feature/x")
	f.commitFile(w1, "feature.txt", "feature\n", "feature commit")
	f.mustGit(w1, "checkout", "-q", "main")
	f.mustGit(w1, "tag", "-a", "v1", "-m", "release v1")

	if out, errOut, err := f.git(w1, "push", "origin", "main", "feature/x"); err != nil {
		t.Fatalf("push main+feature failed: %v\n%s\n%s", err, out, errOut)
	}
	if out, errOut, err := f.git(w1, "push", "origin", "v1"); err != nil {
		t.Fatalf("push tag failed: %v\n%s\n%s", err, out, errOut)
	}
	f.waitSynced("demo")

	// Cloud state + snapshot chain
	b, _ := f.app.StorageManager().Backend("dav")
	st, _, err := txn.ReadState(f.ctx, b, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if st.Generation < 1 || st.Snapshot == nil || st.Lock != nil {
		t.Fatalf("cloud state after push = %+v", st)
	}
	chain, err := f.app.TxnManager().WalkChain(f.ctx, b, "demo", st)
	if err != nil {
		t.Fatalf("WalkChain: %v", err)
	}
	curRefs := chain[0].Snap.Refs
	if curRefs["refs/heads/main"] != c2 || curRefs["refs/heads/feature/x"] == "" || curRefs["refs/tags/v1"] == "" {
		t.Fatalf("cloud refs = %+v (want main=%s)", curRefs, c2)
	}
	if len(chain) == 0 {
		t.Fatal("expected at least one cloud snapshot")
	}

	// Second clone sees content and refs
	w2 := filepath.Join(f.base, "w2")
	f.mustGit(f.base, "clone", "-q", url, w2)
	f.mustGit(w2, "config", "user.name", "Tester")
	f.mustGit(w2, "config", "user.email", "tester@example.test")
	data, err := os.ReadFile(filepath.Join(w2, "README.md"))
	if err != nil || string(data) != "# Hello\n" {
		t.Fatalf("clone content = %q, %v", data, err)
	}
	if got := f.mustGit(w2, "rev-parse", "origin/main"); got != c2 {
		t.Fatalf("clone origin/main = %s, want %s", got, c2)
	}
	if !strings.Contains(f.mustGit(w2, "branch", "-r"), "origin/feature/x") {
		t.Fatal("clone missing origin/feature/x")
	}
	if f.mustGit(w2, "tag", "-l", "v1") != "v1" {
		t.Fatal("clone missing tag v1")
	}

	// Second push then pull in first repo
	c3 := f.commitFile(w2, "second.txt", "second\n", "second commit")
	f.mustGit(w2, "push", "origin", "main")
	f.mustGit(w1, "pull", "--ff-only", "origin", "main")
	if got := f.mustGit(w1, "rev-parse", "HEAD"); got != c3 {
		t.Fatalf("after pull HEAD = %s, want %s", got, c3)
	}

	// Force push back to c2 from w1
	f.mustGit(w1, "reset", "--hard", c2)
	f.mustGit(w1, "push", "--force", "origin", "main")
	w3 := filepath.Join(f.base, "w3")
	f.mustGit(f.base, "clone", "-q", url, w3)
	if got := f.mustGit(w3, "rev-parse", "HEAD"); got != c2 {
		t.Fatalf("after force push clone HEAD = %s, want %s", got, c2)
	}
	if _, err := os.Stat(filepath.Join(w3, "second.txt")); !os.IsNotExist(err) {
		t.Fatalf("force-pushed-away file still present: %v", err)
	}

	// Delete non-default branch
	f.mustGit(w1, "push", "origin", "--delete", "feature/x")
	refsOut := f.mustGit(w1, "ls-remote", "origin")
	if strings.Contains(refsOut, "refs/heads/feature/x") {
		t.Fatal("deleted branch still advertised")
	}

	// Deleting default branch is rejected by server pre-receive hook
	if out, errOut, err := f.git(w2, "push", "origin", "--delete", "main"); err == nil {
		t.Fatalf("deleting default branch unexpectedly succeeded: %s %s", out, errOut)
	}
	f.waitSynced("demo")
	st2, _, _ := txn.ReadState(f.ctx, b, "demo")
	chain2, err := f.app.TxnManager().WalkChain(f.ctx, b, "demo", st2)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := chain2[0].Snap.Refs["refs/heads/main"]; !ok {
		t.Fatal("default branch missing after rejected deletion")
	}
	_ = c1
}

func TestGitSmartHTTPServerLockOnly(t *testing.T) {
	f := newGitFixture(t, webdavtest.Options{BasePath: "/dav", ConditionalPut: false, ServerLock: true}, false)
	f.createRepo("sl", "sha1")
	url := f.cloneURL("sl", f.rwPAT)
	w1 := filepath.Join(f.base, "sl1")
	f.mustGit(f.base, "clone", "-q", url, w1)
	f.mustGit(w1, "config", "user.name", "Tester")
	f.mustGit(w1, "config", "user.email", "tester@example.test")
	c1 := f.commitFile(w1, "a.txt", "alpha\n", "first")
	if out, errOut, err := f.git(w1, "push", "origin", "main"); err != nil {
		t.Fatalf("server-lock push failed: %v\n%s\n%s", err, out, errOut)
	}
	w2 := filepath.Join(f.base, "sl2")
	f.mustGit(f.base, "clone", "-q", url, w2)
	if got := f.mustGit(w2, "rev-parse", "HEAD"); got != c1 {
		t.Fatalf("server-lock clone HEAD = %s, want %s", got, c1)
	}
	data, _ := os.ReadFile(filepath.Join(w2, "a.txt"))
	if string(data) != "alpha\n" {
		t.Fatalf("server-lock clone content = %q", data)
	}
	// Second push works (locks released properly).
	c2 := f.commitFile(w2, "b.txt", "beta\n", "second")
	f.mustGit(w2, "push", "origin", "main")
	f.mustGit(w1, "pull", "--ff-only", "origin", "main")
	if got := f.mustGit(w1, "rev-parse", "HEAD"); got != c2 {
		t.Fatalf("pull after server-lock push HEAD = %s, want %s", got, c2)
	}
}

func TestGitSmartHTTPSHA256Repo(t *testing.T) {
	f := newGitFixture(t, webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true}, false)
	f.createRepo("sha", "sha256")
	url := f.cloneURL("sha", f.rwPAT)
	w := filepath.Join(f.base, "sha-work")
	f.mustGit(f.base, "init", "--quiet", "--initial-branch=main", "--object-format=sha256", w)
	f.mustGit(w, "config", "user.name", "Tester")
	f.mustGit(w, "config", "user.email", "tester@example.test")
	c1 := f.commitFile(w, "hello.txt", "sha256\n", "sha256 commit")
	if len(c1) != 64 {
		t.Fatalf("sha256 commit length = %d", len(c1))
	}
	if out, errOut, err := f.git(w, "push", url, "main"); err != nil {
		t.Fatalf("sha256 push failed: %v\n%s\n%s", err, out, errOut)
	}
	f.waitSynced("sha")
	clone := filepath.Join(f.base, "sha-clone")
	f.mustGit(f.base, "clone", "-q", url, clone)
	if got := f.mustGit(clone, "rev-parse", "HEAD"); got != c1 {
		t.Fatalf("sha256 clone HEAD = %s, want %s", got, c1)
	}
	b, _ := f.app.StorageManager().Backend("dav")
	st, _, _ := txn.ReadState(f.ctx, b, "sha")
	chain, err := f.app.TxnManager().WalkChain(f.ctx, b, "sha", st)
	if err != nil || len(chain) != 1 || len(chain[0].Snap.Refs["refs/heads/main"]) != 64 {
		t.Fatalf("sha256 cloud chain = %+v, %v", chain, err)
	}
}

func TestGitPushQueuedAcrossCloudFailureAndResumes(t *testing.T) {
	f := newGitFixture(t, webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true}, true)
	if f.fault == nil {
		t.Fatal("fault backend not installed")
	}
	f.createRepo("fail", "sha1")
	meta, err := f.app.RepoManager().Resolve(f.ctx, "alice", "fail")
	if err != nil {
		t.Fatal(err)
	}
	url := f.cloneURL("fail", f.rwPAT)
	w1 := filepath.Join(f.base, "f1")
	f.mustGit(f.base, "clone", "-q", url, w1)
	f.mustGit(w1, "config", "user.name", "Tester")
	f.mustGit(w1, "config", "user.email", "tester@example.test")
	c1 := f.commitFile(w1, "one.txt", "one\n", "first")
	f.mustGit(w1, "push", "origin", "main")
	f.waitSynced("fail")
	b, _ := f.app.StorageManager().Backend("dav")
	stBefore, _, _ := txn.ReadState(f.ctx, b, "fail")
	if stBefore.Generation != 1 || stBefore.Snapshot == nil {
		t.Fatalf("baseline state = %+v", stBefore)
	}

	// Fail per-file uploads while Git pushes: the push is still accepted into
	// the durable local cache and queued for background upload.
	f.fault.SetUploadFailure(true)
	c2 := f.commitFile(w1, "two.txt", "two\n", "second")
	if out, errOut, err := f.git(w1, "push", "origin", "main"); err != nil {
		t.Fatalf("push should succeed into local durable queue: %v\n%s\n%s", err, out, errOut)
	}
	// Wait until the background worker marks the connection with an error.
	deadline := time.Now().Add(3 * time.Second)
	for {
		q, _ := f.app.RepoManager().DebugQueue(meta.RepoID)
		target := q.Targets["dav"]
		if target != nil && target.Status == "error" && len(target.Pending) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("queue did not record upload failure: %+v", target)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Local clone/fetch sees the commit immediately; cloud copy is still old.
	w2 := filepath.Join(f.base, "f2")
	f.mustGit(f.base, "clone", "-q", url, w2)
	if got := f.mustGit(w2, "rev-parse", "HEAD"); got != c2 {
		t.Fatalf("local clone after queued push HEAD = %s, want %s", got, c2)
	}
	stDuring, _, _ := txn.ReadState(f.ctx, b, "fail")
	if stDuring.Generation != 1 {
		t.Fatalf("cloud state advanced while uploads failing: %+v", stDuring)
	}
	// Staged per-file cache exists while verified uploads are pending.
	staging := filepath.Join(f.app.DataDir(), "queue", meta.RepoID, "staging", "dav")
	entries, _ := os.ReadDir(staging)
	if len(entries) == 0 {
		t.Fatal("expected staged per-file cache during failed sync")
	}
	// Each queued file is staged individually as <kind>-<oid>.
	for _, e := range entries {
		if !(strings.HasPrefix(e.Name(), "blob-") || strings.HasPrefix(e.Name(), "object-") || strings.HasPrefix(e.Name(), "tree-")) {
			t.Fatalf("unexpected staged file %s", e.Name())
		}
	}

	// Restore connectivity: the retry endpoint wakes the queue and converges.
	f.fault.SetUploadFailure(false)
	if _, err := f.app.RepoManager().RetryConnection(f.ctx, meta.RepoID, "dav"); err != nil {
		t.Fatal(err)
	}
	f.waitSynced("fail")
	stAfter, _, err := txn.ReadState(f.ctx, b, "fail")
	if err != nil {
		t.Fatal(err)
	}
	if stAfter.Generation < 2 || stAfter.Snapshot == nil || stAfter.Lock != nil {
		t.Fatalf("cloud state after recovered sync = %+v", stAfter)
	}
	chain, _ := f.app.TxnManager().WalkChain(f.ctx, b, "fail", stAfter)
	if len(chain) == 0 || chain[0].Snap.Refs["refs/heads/main"] != c2 {
		t.Fatalf("cloud refs after recovered sync = %+v", chain)
	}
	// After successful verification, staged cache files are removed.
	entries, _ = os.ReadDir(staging)
	if len(entries) != 0 {
		t.Fatalf("staged cache not cleaned after verification: %v", entries)
	}
	// And a fresh clone from cloud-backed state would contain the file.
	w3 := filepath.Join(f.base, "f3")
	f.mustGit(f.base, "clone", "-q", url, w3)
	if _, err := os.Stat(filepath.Join(w3, "two.txt")); err != nil {
		t.Fatalf("fresh clone missing queued content: %v", err)
	}
	_ = c1
}

func TestGitSmartHTTPAuthProtocolAndErrors(t *testing.T) {
	f := newGitFixture(t, webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true}, false)
	f.createRepo("authrepo", "sha1")

	do := func(method, path, tok string, headers map[string]string, body io.Reader) (*http.Response, string) {
		req, _ := http.NewRequest(method, f.http.URL+path, body)
		if tok != "" {
			req.SetBasicAuth("alice", tok)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(b)
	}

	// Health endpoints
	for _, p := range []string{"/healthz", "/readyz"} {
		resp, body := do("GET", p, "", nil, nil)
		if resp.StatusCode != 200 || !strings.Contains(body, `"ok"`) && !strings.Contains(body, `"ready"`) {
			t.Errorf("%s => %d %s", p, resp.StatusCode, body)
		}
	}
	// No auth -> 401 with WWW-Authenticate
	resp, _ := do("GET", "/alice/authrepo.git/info/refs?service=git-upload-pack", "", nil, nil)
	if resp.StatusCode != 401 || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("no auth => %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	// Invalid PAT -> 401
	if resp, _ := do("GET", "/alice/authrepo.git/info/refs?service=git-upload-pack", "gitol_pat_deadbeefdeadbeef_wrong", nil, nil); resp.StatusCode != 401 {
		t.Fatalf("invalid PAT => %d", resp.StatusCode)
	}
	// Read PAT: upload-pack advertisement 200 with smart header; protocol v2 capability advertisement.
	resp, body := do("GET", "/alice/authrepo.git/info/refs?service=git-upload-pack", f.roPAT, map[string]string{"Git-Protocol": "version=2"}, nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/x-git-upload-pack-advertisement" || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("upload-pack advert => %d ct=%q body=%q", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	if !strings.HasPrefix(body, "001e# service=git-upload-pack\n0000") {
		t.Fatalf("smart prefix missing: %q", body[:min(len(body), 40)])
	}
	if !strings.Contains(body, "version 2") {
		t.Fatalf("protocol v2 capability advertisement missing: %q", body)
	}
	// Read PAT cannot advertise receive-pack (write scope required).
	if resp, _ := do("GET", "/alice/authrepo.git/info/refs?service=git-receive-pack", f.roPAT, nil, nil); resp.StatusCode != 403 {
		t.Fatalf("read PAT receive-pack advert => %d, want 403", resp.StatusCode)
	}
	if resp, _ := do("GET", "/alice/authrepo.git/info/refs?service=git-receive-pack", f.rwPAT, nil, nil); resp.StatusCode != 200 {
		t.Fatalf("write PAT receive-pack advert => %d, want 200", resp.StatusCode)
	}
	// Bad service
	if resp, _ := do("GET", "/alice/authrepo.git/info/refs?service=evil", f.roPAT, nil, nil); resp.StatusCode != 400 {
		t.Fatalf("bad service => %d", resp.StatusCode)
	}
	// Unknown repo / invalid owner
	if resp, _ := do("GET", "/alice/nope.git/info/refs?service=git-upload-pack", f.rwPAT, nil, nil); resp.StatusCode != 404 {
		t.Fatalf("unknown repo => %d", resp.StatusCode)
	}
	if resp, _ := do("GET", "/API/x/info/refs?service=git-upload-pack", f.rwPAT, nil, nil); resp.StatusCode != 404 {
		t.Fatalf("invalid owner => %d", resp.StatusCode)
	}
	// Read-only PAT clone works but push is rejected (403).
	roURL := f.cloneURL("authrepo", f.roPAT)
	w := filepath.Join(f.base, "ro-work")
	f.mustGit(f.base, "clone", "-q", roURL, w)
	f.mustGit(w, "config", "user.name", "Tester")
	f.mustGit(w, "config", "user.email", "tester@example.test")
	f.commitFile(w, "x.txt", "x\n", "x")
	if out, errOut, err := f.git(w, "push", "origin", "main"); err == nil {
		t.Fatalf("read-only PAT push unexpectedly succeeded: %s %s", out, errOut)
	}
	// Write PAT push works.
	f.mustGit(w, "push", f.cloneURL("authrepo", f.rwPAT), "main")
	// Unsupported content encoding on POST -> 415/401 path? with auth should 415 for receive-pack? upload-pack uses openRequestBody 400.
	req, _ := http.NewRequest("POST", f.http.URL+"/alice/authrepo.git/git-upload-pack", strings.NewReader("x"))
	req.SetBasicAuth("alice", f.rwPAT)
	req.Header.Set("Content-Encoding", "br")
	resp3, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != 400 && resp3.StatusCode != 415 {
		t.Fatalf("unsupported encoding status = %d", resp3.StatusCode)
	}
}

func TestAppPQTLSStart(t *testing.T) {
	base := t.TempDir()
	cfgPath := filepath.Join(base, "gitol.toml")
	cfg := config.Default()
	require := true
	cfg.Server.Bind = "127.0.0.1:0"
	cfg.Server.PublicURL = "https://localhost"
	cfg.Server.DataDir = "./data"
	cfg.Server.TLSEnabled = true
	cfg.Server.TLSRequirePQ = &require
	if err := config.SaveNew(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := instance.NewPaths(loaded.DataDirPath(cfgPath))
	if err := instance.EnsureDirs(paths); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.InitStore(paths.AuthFile, testAdminPW, time.Now); err != nil {
		t.Fatal(err)
	}
	app, err := server.New(server.Options{ConfigPath: cfgPath, Config: loaded, ConfigStore: &config.Store{Path: cfgPath}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	defer app.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- app.Start(ctx) }()
	deadline := time.Now().Add(3 * time.Second)
	addr := ""
	for time.Now().Before(deadline) {
		if addr = app.Addr(); addr != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if addr == "" {
		t.Fatal("server did not start listening")
	}
	// Auto-generated ML-DSA-65 certificate must exist. Start publishes the listen
	// address before TLS setup finishes, so wait for the certificate file (or a
	// startup error) before reading it.
	certPath := filepath.Join(app.DataDir(), "tls", "cert.pem")
	var certPEM []byte
	certDeadline := time.Now().Add(10 * time.Second)
	for {
		if data, rerr := os.ReadFile(certPath); rerr == nil && len(data) > 0 {
			certPEM = data
			break
		}
		select {
		case serr := <-errCh:
			t.Fatalf("app.Start exited before TLS was ready: %v", serr)
		default:
		}
		if time.Now().After(certDeadline) {
			t.Fatal("auto cert was not generated before deadline")
		}
		time.Sleep(10 * time.Millisecond)
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("auto cert not PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cert.PublicKey.(*mldsa.PublicKey); !ok {
		t.Fatalf("auto cert public key type = %T", cert.PublicKey)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	pqClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.X25519MLKEM768}}}}
	resp, err := pqClient.Get("https://" + addr + "/healthz")
	if err != nil {
		t.Fatalf("PQ TLS GET /healthz failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"ok"`) {
		t.Fatalf("healthz over TLS = %d %s", resp.StatusCode, body)
	}
	if resp.TLS == nil || resp.TLS.CurveID != tls.X25519MLKEM768 || resp.TLS.Version != tls.VersionTLS13 {
		t.Fatalf("negotiated TLS = %+v", resp.TLS)
	}
	if len(resp.TLS.PeerCertificates) == 0 {
		t.Fatal("missing peer cert")
	}
	if _, ok := resp.TLS.PeerCertificates[0].PublicKey.(*mldsa.PublicKey); !ok {
		t.Fatal("served peer cert is not ML-DSA")
	}
	info := app.TLSInfo()
	if !info.RequirePQ || !info.IsPQCert || len(info.Warnings) != 0 {
		t.Fatalf("TLSInfo = %+v", info)
	}
	// Classical-only client must fail handshake.
	classical := &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.X25519, tls.CurveP256}}
	if c, err := tls.Dial("tcp", addr, classical); err == nil {
		c.Close()
		t.Fatal("classical-only TLS client unexpectedly connected")
	}
	cancel()
	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("app.Start returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("app.Start did not stop after cancel")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var _ = format.SchemaState
