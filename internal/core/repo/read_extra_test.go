package repo_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/core/repo"
)

func newPlainRepo(t *testing.T) (*gitx.Runner, string, func(args ...string) string) {
	t.Helper()
	ctx := context.Background()
	base := t.TempDir()
	r, err := gitx.NewRunner("git", "2.40", filepath.Join(base, "home"), filepath.Join(base, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		out, stderr, err := r.Run(ctx, dir, args...)
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, stderr)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "--quiet", "--initial-branch=main")
	run("config", "user.name", "Tester")
	run("config", "user.email", "tester@example.test")
	return r, dir, run
}

func writeRepoFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMergeCommitDiffUsesFirstParent(t *testing.T) {
	ctx := context.Background()
	r, dir, run := newPlainRepo(t)
	writeRepoFile(t, dir, "a.txt", "base\n")
	run("add", ".")
	run("commit", "-q", "-m", "base")
	run("checkout", "-q", "-b", "feature")
	writeRepoFile(t, dir, "feature.txt", "feature line\n")
	run("add", ".")
	run("commit", "-q", "-m", "add feature")
	run("checkout", "-q", "main")
	writeRepoFile(t, dir, "main.txt", "main line\n")
	run("add", ".")
	run("commit", "-q", "-m", "main change")
	run("merge", "--no-ff", "-q", "feature", "-m", "merge feature")
	mergeSHA := run("rev-parse", "HEAD")

	diff, err := repo.GetCommitDiff(ctx, r, dir, mergeSHA)
	if err != nil {
		t.Fatalf("GetCommitDiff(merge): %v", err)
	}
	if diff.Patch == "" {
		t.Fatal("merge commit diff is empty")
	}
	if !strings.Contains(diff.Patch, "feature.txt") || !strings.Contains(diff.Patch, "+feature line") {
		t.Fatalf("merge diff missing feature change:\n%s", diff.Patch)
	}
	if strings.Contains(diff.Patch, "main.txt") {
		t.Fatalf("merge diff should be against first parent only, got main.txt changes:\n%s", diff.Patch)
	}
	found := false
	for _, f := range diff.Files {
		if f.Path == "feature.txt" && f.Additions == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("merge numstat files = %+v, want feature.txt +1", diff.Files)
	}
}

func TestResolveCommitPrefersBranchOverSameNamedTag(t *testing.T) {
	ctx := context.Background()
	r, dir, run := newPlainRepo(t)
	writeRepoFile(t, dir, "a.txt", "tag commit\n")
	run("add", ".")
	run("commit", "-q", "-m", "tagged")
	tagCommit := run("rev-parse", "HEAD")
	run("tag", "v1")
	run("checkout", "-q", "-b", "v1")
	writeRepoFile(t, dir, "a.txt", "branch commit\n")
	run("add", ".")
	run("commit", "-q", "-m", "branch head")
	branchCommit := run("rev-parse", "HEAD")

	got, err := repo.ResolveCommit(ctx, r, dir, "v1")
	if err != nil || got != branchCommit {
		t.Fatalf("ResolveCommit(v1) = %q, %v; want branch %q", got, err, branchCommit)
	}
	got, err = repo.ResolveCommit(ctx, r, dir, "refs/tags/v1")
	if err != nil || got != tagCommit {
		t.Fatalf("ResolveCommit(refs/tags/v1) = %q, %v; want tag %q", got, err, tagCommit)
	}
	got, err = repo.ResolveCommit(ctx, r, dir, "refs/heads/v1")
	if err != nil || got != branchCommit {
		t.Fatalf("ResolveCommit(refs/heads/v1) = %q, %v; want branch %q", got, err, branchCommit)
	}
}
