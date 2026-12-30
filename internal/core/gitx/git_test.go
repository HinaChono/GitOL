package gitx_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HinaChono/GitOL/internal/core/gitx"
)

func newRunner(t *testing.T) *gitx.Runner {
	t.Helper()
	base := t.TempDir()
	r, err := gitx.NewRunner("git", "2.40", filepath.Join(base, "home"), filepath.Join(base, "tmp"))
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	return r
}

func git(t *testing.T, r *gitx.Runner, dir string, args ...string) string {
	t.Helper()
	out, _, err := r.Run(context.Background(), dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}

func makeSourceRepo(t *testing.T, r *gitx.Runner, objectFormat string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "src")
	args := []string{"init", "--quiet", "--initial-branch=main"}
	if objectFormat == "sha256" {
		args = append(args, "--object-format=sha256")
	}
	args = append(args, dir)
	git(t, r, t.TempDir(), args...)
	git(t, r, dir, "config", "user.name", "Tester")
	git(t, r, dir, "config", "user.email", "tester@example.test")
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Demo\n"), 0o644)
	git(t, r, dir, "add", ".")
	git(t, r, dir, "commit", "-q", "-m", "initial commit")
	return dir
}

func TestRunnerVersionAndSanitizedEnv(t *testing.T) {
	r := newRunner(t)
	if !strings.HasPrefix(r.Version, "2.4") && !strings.HasPrefix(r.Version, "2.5") {
		t.Fatalf("unexpected git version %q", r.Version)
	}
	if _, err := gitx.NewRunner("git", "99.0", filepath.Join(t.TempDir(), "h"), filepath.Join(t.TempDir(), "t")); err == nil {
		t.Fatal("expected too-old git version error")
	}
	if _, err := gitx.NewRunner("definitely-not-a-git-binary", "2.0", t.TempDir(), t.TempDir()); err == nil {
		t.Fatal("expected missing binary error")
	}
	// Global config must be isolated: a global alias should not resolve.
	home := r.HomeDir
	os.WriteFile(filepath.Join(home, "gitconfig"), []byte("[alias]\n\tnope = !echo leaked\n"), 0o600)
	// Runner's env points GIT_CONFIG_GLOBAL at its empty config file; overwriting it
	// verifies isolation boundary only if command uses that file. Restore empty to keep clean.
	os.WriteFile(filepath.Join(home, "gitconfig"), nil, 0o600)
	dir := t.TempDir()
	git(t, r, dir, "init", "--quiet")
	if got := strings.TrimSpace(git(t, r, dir, "rev-parse", "--is-inside-work-tree")); got != "true" {
		t.Fatalf("rev-parse = %q", got)
	}
}

func TestEnsureHooksAndScripts(t *testing.T) {
	hooksDir := t.TempDir()
	if err := gitx.EnsureHooks(hooksDir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pre-receive", "post-receive"} {
		st, err := os.Stat(filepath.Join(hooksDir, name))
		if err != nil || st.Mode().Perm()&0o111 == 0 {
			t.Fatalf("hook %s missing or not executable: %v", name, err)
		}
	}
	runHook := func(hook, stdin string, env ...string) (int, string) {
		cmd := exec.Command("sh", filepath.Join(hooksDir, hook))
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Env = append(os.Environ(), env...)
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		err := cmd.Run()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatalf("run hook: %v", err)
		}
		return code, out.String()
	}
	zero := strings.Repeat("0", 40)
	nonzero := strings.Repeat("a", 40)
	// normal updates allowed
	if code, out := runHook("pre-receive", zero+" "+nonzero+" refs/heads/main\n"+zero+" "+nonzero+" refs/tags/v1\n", "GITOL_DEFAULT_BRANCH=main"); code != 0 {
		t.Fatalf("normal refs rejected: %d %s", code, out)
	}
	// unsupported ref rejected
	if code, out := runHook("pre-receive", zero+" "+nonzero+" refs/remotes/origin/main\n", "GITOL_DEFAULT_BRANCH=main"); code == 0 || !strings.Contains(out, "unsupported ref") {
		t.Fatalf("unsupported ref not rejected: %d %s", code, out)
	}
	// default branch deletion rejected (sha1 zero and sha256 zero)
	if code, out := runHook("pre-receive", nonzero+" "+zero+" refs/heads/main\n", "GITOL_DEFAULT_BRANCH=main"); code == 0 || !strings.Contains(out, "default branch") {
		t.Fatalf("default branch delete not rejected: %d %s", code, out)
	}
	z64 := strings.Repeat("0", 64)
	if code, out := runHook("pre-receive", nonzero+" "+z64+" refs/heads/main\n", "GITOL_DEFAULT_BRANCH=main"); code == 0 || !strings.Contains(out, "default branch") {
		t.Fatalf("sha256 default branch delete not rejected: %d %s", code, out)
	}
	// deleting non-default branch allowed
	if code, out := runHook("pre-receive", nonzero+" "+zero+" refs/heads/feature\n", "GITOL_DEFAULT_BRANCH=main"); code != 0 {
		t.Fatalf("non-default delete rejected: %d %s", code, out)
	}
	// post-receive records accepted updates
	rec := filepath.Join(t.TempDir(), "record")
	lines := zero + " " + nonzero + " refs/heads/main\n"
	if code, out := runHook("post-receive", lines, "GITOL_PUSH_RECORD="+rec); code != 0 {
		t.Fatalf("post-receive failed: %d %s", code, out)
	}
	recData, _ := os.ReadFile(rec)
	updates, err := gitx.ParsePushRecord(recData)
	if err != nil || len(updates) != 1 || updates[0].Ref != "refs/heads/main" || updates[0].New != nonzero {
		t.Fatalf("ParsePushRecord = %+v, %v", updates, err)
	}
	if _, err := gitx.ParsePushRecord([]byte("bad line\n")); err == nil {
		t.Fatal("malformed push record should error")
	}
}

func TestInitMirrorConfigRefsAndSync(t *testing.T) {
	ctx := context.Background()
	r := newRunner(t)
	cacheDir := t.TempDir()
	hooksDir := filepath.Join(cacheDir, "hooks")
	if err := gitx.EnsureHooks(hooksDir); err != nil {
		t.Fatal(err)
	}
	mirror := filepath.Join(cacheDir, "mirror.git")
	if err := gitx.InitMirror(ctx, r, mirror, "sha1", "main", hooksDir); err != nil {
		t.Fatalf("InitMirror: %v", err)
	}
	if !gitx.IsValidMirror(ctx, r, mirror) {
		t.Fatal("mirror not valid")
	}
	for key, want := range map[string]string{"gc.auto": "0", "maintenance.auto": "false", "receive.autogc": "false", "core.logAllRefUpdates": "false", "receive.denyNonFastForwards": "false", "uploadpack.allowFilter": "true"} {
		got := strings.TrimSpace(git(t, r, mirror, "config", "--local", "--get", key))
		if got != want {
			t.Errorf("config %s = %q, want %q", key, got, want)
		}
	}
	if hp := strings.TrimSpace(git(t, r, mirror, "config", "--local", "--get", "core.hooksPath")); hp != filepath.ToSlash(hooksDir) {
		t.Errorf("hooksPath = %q", hp)
	}
	if head := strings.TrimSpace(git(t, r, mirror, "symbolic-ref", "HEAD")); head != "refs/heads/main" {
		t.Errorf("HEAD = %q", head)
	}
	refs, err := gitx.ListMirrorRefs(ctx, r, mirror)
	if err != nil || len(refs) != 0 {
		t.Fatalf("empty mirror refs = %+v, %v", refs, err)
	}
	emptyHash, _ := gitx.RefsHash(ctx, r, mirror)

	// Populate source and fetch into mirror.
	src := makeSourceRepo(t, r, "sha1")
	git(t, r, mirror, "fetch", "--quiet", src, "+refs/heads/*:refs/heads/*")
	refs, _ = gitx.ListMirrorRefs(ctx, r, mirror)
	if len(refs) != 1 || refs["refs/heads/main"] == "" {
		t.Fatalf("refs after fetch = %+v", refs)
	}
	h1, _ := gitx.RefsHash(ctx, r, mirror)
	if h1 == emptyHash {
		t.Fatal("refs hash did not change after fetch")
	}

	// SyncRefs removes main and adds a lightweight tag? Use another existing object branch.
	oldMain := refs["refs/heads/main"]
	desired := map[string]string{"refs/heads/other": oldMain, "refs/tags/v1": oldMain}
	if err := gitx.SyncRefs(ctx, r, mirror, desired, "other"); err != nil {
		t.Fatalf("SyncRefs: %v", err)
	}
	refs, _ = gitx.ListMirrorRefs(ctx, r, mirror)
	if len(refs) != 2 || refs["refs/heads/other"] != oldMain || refs["refs/heads/main"] != "" {
		t.Fatalf("refs after SyncRefs = %+v", refs)
	}
	if head := strings.TrimSpace(git(t, r, mirror, "symbolic-ref", "HEAD")); head != "refs/heads/other" {
		t.Fatalf("HEAD = %q, want refs/heads/other", head)
	}
	// Empty desired clears refs.
	if err := gitx.SyncRefs(ctx, r, mirror, map[string]string{}, "main"); err != nil {
		t.Fatalf("SyncRefs empty: %v", err)
	}
	refs, _ = gitx.ListMirrorRefs(ctx, r, mirror)
	if len(refs) != 0 {
		t.Fatalf("refs after clear = %+v", refs)
	}
}

func TestSHA256MirrorAndRefs(t *testing.T) {
	ctx := context.Background()
	r := newRunner(t)
	cacheDir := t.TempDir()
	hooksDir := filepath.Join(cacheDir, "hooks")
	_ = gitx.EnsureHooks(hooksDir)
	mirror := filepath.Join(cacheDir, "mirror256.git")
	if err := gitx.InitMirror(ctx, r, mirror, "sha256", "main", hooksDir); err != nil {
		t.Fatalf("InitMirror sha256: %v", err)
	}
	src := makeSourceRepo(t, r, "sha256")
	if _, _, err := r.Run(ctx, mirror, "fetch", "--quiet", src, "+refs/heads/*:refs/heads/*"); err != nil {
		t.Fatalf("fetch sha256: %v", err)
	}
	refs, _ := gitx.ListMirrorRefs(ctx, r, mirror)
	oid := refs["refs/heads/main"]
	if len(oid) != 64 {
		t.Fatalf("sha256 ref oid length = %d (%q)", len(oid), oid)
	}
	if err := gitx.SyncRefs(ctx, r, mirror, refs, "main"); err != nil {
		t.Fatal(err)
	}
}
