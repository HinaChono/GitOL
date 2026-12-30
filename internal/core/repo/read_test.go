package repo_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/core/repo"
)

type fixture struct {
	r      *gitx.Runner
	dir    string
	main2  string
	main1  string
	feat   string
	tagOID string
}

func newFixture(t *testing.T, objectFormat string) fixture {
	t.Helper()
	ctx := context.Background()
	base := t.TempDir()
	r, err := gitx.NewRunner("git", "2.40", filepath.Join(base, "home"), filepath.Join(base, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) string {
		out, stderr, err := r.Run(ctx, dir, args...)
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, stderr)
		}
		return string(out)
	}
	src := filepath.Join(base, "src")
	initArgs := []string{"init", "--quiet", "--initial-branch=main"}
	if objectFormat == "sha256" {
		initArgs = append(initArgs, "--object-format=sha256")
	}
	initArgs = append(initArgs, src)
	run(base, initArgs...)
	run(src, "config", "user.name", "Tester")
	run(src, "config", "user.email", "tester@example.test")
	os.MkdirAll(filepath.Join(src, "dir"), 0o755)
	os.WriteFile(filepath.Join(src, "README.md"), []byte("# Demo\n"), 0o644)
	os.WriteFile(filepath.Join(src, "dir", "file.txt"), []byte("hello\n"), 0o644)
	os.WriteFile(filepath.Join(src, "dir", "中文 文件.txt"), []byte("你好\n"), 0o644)
	os.WriteFile(filepath.Join(src, "bin.dat"), []byte{0x00, 0x01, 0x02, 'a', 'b'}, 0o644)
	os.WriteFile(filepath.Join(src, "big.txt"), bytes.Repeat([]byte("x"), 200), 0o644)
	run(src, "add", ".")
	run(src, "commit", "-q", "-m", "initial commit\n\nbody line\nsecond body line")
	main1 := strings.TrimSpace(run(src, "rev-parse", "HEAD"))
	run(src, "tag", "-a", "v1", "-m", "release v1")
	tagOID := strings.TrimSpace(run(src, "rev-parse", "v1"))
	run(src, "checkout", "-q", "-b", "feature/x")
	os.WriteFile(filepath.Join(src, "feature.txt"), []byte("feature\n"), 0o644)
	run(src, "add", ".")
	run(src, "commit", "-q", "-m", "add feature")
	feat := strings.TrimSpace(run(src, "rev-parse", "HEAD"))
	run(src, "checkout", "-q", "main")
	os.WriteFile(filepath.Join(src, "README.md"), []byte("# Demo v2\n"), 0o644)
	run(src, "add", ".")
	run(src, "commit", "-q", "-m", "update readme")
	main2 := strings.TrimSpace(run(src, "rev-parse", "HEAD"))

	cacheDir := filepath.Join(base, "cache")
	hooks := filepath.Join(cacheDir, "hooks")
	if err := gitx.EnsureHooks(hooks); err != nil {
		t.Fatal(err)
	}
	mirror := filepath.Join(cacheDir, "mirror.git")
	if err := gitx.InitMirror(ctx, r, mirror, objectFormat, "main", hooks); err != nil {
		t.Fatal(err)
	}
	run(mirror, "fetch", "--quiet", src, "+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*")
	refs, err := gitx.ListMirrorRefs(ctx, r, mirror)
	if err != nil {
		t.Fatal(err)
	}
	if err := gitx.SyncRefs(ctx, r, mirror, refs, "main"); err != nil {
		t.Fatal(err)
	}
	return fixture{r: r, dir: mirror, main2: main2, main1: main1, feat: feat, tagOID: tagOID}
}

func TestValidateRefInput(t *testing.T) {
	valid := []string{"main", "feature/x", "v1.0.0", "refs/heads/main", "refs/tags/v1.0.0", strings.Repeat("a", 40), "abcd"}
	for _, ref := range valid {
		if err := repo.ValidateRefInput(ref); err != nil {
			t.Errorf("valid ref %q rejected: %v", ref, err)
		}
	}
	invalid := []string{"", "-main", "--help", "a..b", "../main", "refs/remotes/origin/main", "refs/notes/x", "a b", "a:b", "a^{commit}", "a\nb", "refs/heads/main..x"}
	for _, ref := range invalid {
		if err := repo.ValidateRefInput(ref); err == nil {
			t.Errorf("invalid ref %q accepted", ref)
		}
	}
}

func TestRefsAndCommitReadModels(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "sha1")
	branches, tags, err := repo.ListRefs(ctx, f.r, f.dir, "main")
	if err != nil {
		t.Fatalf("ListRefs: %v", err)
	}
	if len(branches) != 2 || branches[0].Name != "feature/x" || branches[1].Name != "main" || !branches[1].IsDefault || branches[1].Commit != f.main2 || branches[0].Commit != f.feat {
		t.Fatalf("branches = %+v", branches)
	}
	if len(tags) != 1 || tags[0].Name != "v1" || !tags[0].Annotated || tags[0].Commit != f.main1 || tags[0].TagOID != f.tagOID {
		t.Fatalf("tags = %+v", tags)
	}
	for ref, want := range map[string]string{"main": f.main2, "feature/x": f.feat, "v1": f.main1, "refs/heads/main": f.main2, "refs/tags/v1": f.main1} {
		got, err := repo.ResolveCommit(ctx, f.r, f.dir, ref)
		if err != nil || got != want {
			t.Errorf("ResolveCommit(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}
	if _, err := repo.ResolveCommit(ctx, f.r, f.dir, "does-not-exist"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("missing ref err = %v", err)
	}
	if _, err := repo.ResolveCommit(ctx, f.r, f.dir, "--help"); err == nil {
		t.Error("option-like ref should fail validation")
	}

	commits, more, err := repo.ListCommits(ctx, f.r, f.dir, "main", "", 1, 0)
	if err != nil || len(commits) != 1 || commits[0].SHA != f.main2 || !more {
		t.Fatalf("ListCommits page1 = %+v more=%v err=%v", commits, more, err)
	}
	commits, more, err = repo.ListCommits(ctx, f.r, f.dir, "main", "", 10, 1)
	if err != nil || len(commits) != 1 || commits[0].SHA != f.main1 || more {
		t.Fatalf("ListCommits page2 = %+v more=%v err=%v", commits, more, err)
	}
	if commits[0].Subject != "initial commit" || len(commits[0].Parents) != 0 || !strings.Contains(commits[0].Body, "second body line") {
		t.Fatalf("commit fields wrong: %+v", commits[0])
	}
	commits, _, err = repo.ListCommits(ctx, f.r, f.dir, "main", "dir/file.txt", 10, 0)
	if err != nil || len(commits) != 1 || commits[0].SHA != f.main1 {
		t.Fatalf("path-filtered log = %+v, %v", commits, err)
	}
	detail, err := repo.CommitDetail(ctx, f.r, f.dir, f.main2)
	if err != nil || detail.SHA != f.main2 || len(detail.Parents) != 1 || detail.Parents[0] != f.main1 || detail.Subject != "update readme" {
		t.Fatalf("CommitDetail = %+v, %v", detail, err)
	}
	if _, err := repo.CommitDetail(ctx, f.r, f.dir, strings.Repeat("0", 40)); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("missing commit err = %v", err)
	}
	if _, err := repo.CommitDetail(ctx, f.r, f.dir, "--help"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("bad commit input err = %v", err)
	}
}

func TestTreeBlobAndRaw(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "sha1")
	commit, entries, err := repo.ListTree(ctx, f.r, f.dir, "main", "")
	if err != nil || commit != f.main2 {
		t.Fatalf("root tree commit=%q err=%v", commit, err)
	}
	names := make([]string, len(entries))
	types := map[string]string{}
	for i, e := range entries {
		names[i] = e.Name
		types[e.Name] = e.Type
	}
	if strings.Join(names, ",") != "README.md,big.txt,bin.dat,dir" || types["dir"] != "dir" || types["README.md"] != "file" {
		t.Fatalf("root entries = %v types=%v", names, types)
	}
	_, dirEntries, err := repo.ListTree(ctx, f.r, f.dir, "main", "dir")
	if err != nil || len(dirEntries) != 2 {
		t.Fatalf("dir entries = %+v err=%v", dirEntries, err)
	}
	if _, _, err := repo.ListTree(ctx, f.r, f.dir, "main", "dir/file.txt"); !errors.Is(err, repo.ErrNotDirectory) {
		t.Errorf("file tree err = %v, want ErrNotDirectory", err)
	}
	for _, bad := range []string{"../etc", "dir/../file.txt", "/dir", "dir/", "nope", "."} {
		if _, _, err := repo.ListTree(ctx, f.r, f.dir, "main", bad); err == nil {
			t.Errorf("invalid path %q accepted", bad)
		}
	}
	if _, _, err := repo.ListTree(ctx, f.r, f.dir, "main", "missing"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("missing path err = %v", err)
	}

	before, after, err := repo.ListRefs(ctx, f.r, f.dir, "main")
	if err != nil {
		t.Fatal(err)
	}
	_ = before
	var featureCommit string
	for _, b := range authors(before, after) {
		if b.Name == "feature/x" {
			featureCommit = b.Commit
		}
	}
	_ = featureCommit

	blob, err := repo.GetBlob(ctx, f.r, f.dir, "main", "README.md", 0)
	if err != nil || blob.Content != "# Demo v2\n" || blob.Binary || blob.Truncated || blob.OID == "" {
		t.Fatalf("README blob = %+v err=%v", blob, err)
	}
	bin, err := repo.GetBlob(ctx, f.r, f.dir, "main", "bin.dat", 0)
	if err != nil || !bin.Binary || bin.Content != "" || bin.Size != 5 {
		t.Fatalf("bin blob = %+v err=%v", bin, err)
	}
	large, err := repo.GetBlob(ctx, f.r, f.dir, "main", "big.txt", 64)
	if err != nil || !large.Truncated || large.Content != "" || large.Size != 200 {
		t.Fatalf("large blob = %+v err=%v", large, err)
	}
	uni, err := repo.GetBlob(ctx, f.r, f.dir, "feature/x", "dir/中文 文件.txt", 0)
	if err != nil || uni.Content != "你好\n" {
		t.Fatalf("unicode blob = %+v err=%v", uni, err)
	}
	if _, err := repo.GetBlob(ctx, f.r, f.dir, "main", "dir", 0); !errors.Is(err, repo.ErrNotFile) {
		t.Errorf("directory blob err = %v, want ErrNotFile", err)
	}
	if _, err := repo.GetBlob(ctx, f.r, f.dir, "main", "missing.txt", 0); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("missing blob err = %v", err)
	}
	rb, err := repo.ResolveBlob(ctx, f.r, f.dir, "main", "dir/file.txt")
	if err != nil || rb.Size != 6 || rb.Name != "file.txt" {
		t.Fatalf("ResolveBlob = %+v, %v", rb, err)
	}
	var buf bytes.Buffer
	if err := repo.WriteBlob(ctx, f.r, f.dir, rb.OID, &buf); err != nil || buf.String() != "hello\n" {
		t.Fatalf("WriteBlob = %q, %v", buf.String(), err)
	}
	if err := repo.WriteBlob(ctx, f.r, f.dir, "--help", &buf); err == nil {
		t.Error("invalid oid should fail")
	}
}

// authors returns the refs slice (helper to avoid unused variable noise).
func authors(a, b []repo.RefInfo) []repo.RefInfo { return append(a, b...) }

func TestDiffAndArchive(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "sha1")
	diff, err := repo.GetCommitDiff(ctx, f.r, f.dir, f.main2)
	if err != nil {
		t.Fatalf("GetCommitDiff: %v", err)
	}
	if diff.Truncated || !strings.Contains(diff.Patch, "+# Demo v2") || !strings.Contains(diff.Patch, "README.md") {
		t.Fatalf("diff patch unexpected: %+v", diff)
	}
	if len(diff.Files) != 1 || diff.Files[0].Path != "README.md" || diff.Files[0].Additions != 1 || diff.Files[0].Deletions != 1 {
		t.Fatalf("diff files = %+v", diff.Files)
	}
	if _, err := repo.GetCommitDiff(ctx, f.r, f.dir, "not-a-sha"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("bad sha diff err = %v", err)
	}
	// Root commit diff (initial commit)
	diff1, err := repo.GetCommitDiff(ctx, f.r, f.dir, f.main1)
	if err != nil || len(diff1.Files) < 4 {
		t.Fatalf("root diff files = %+v err=%v", diff1.Files, err)
	}

	// tar.gz archive
	var tgz bytes.Buffer
	if err := repo.WriteArchive(ctx, f.r, f.dir, "main", "tar.gz", &tgz); err != nil {
		t.Fatalf("tar.gz archive: %v", err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(tgz.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	tarNames := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		tarNames[strings.TrimPrefix(h.Name, "./")] = true
	}
	gz.Close()
	for _, want := range []string{"README.md", "dir/file.txt"} {
		if !tarNames[want] {
			t.Errorf("tar missing %q; got %v", want, tarNames)
		}
	}
	// zip archive
	var zbuf bytes.Buffer
	if err := repo.WriteArchive(ctx, f.r, f.dir, "feature/x", "zip", &zbuf); err != nil {
		t.Fatalf("zip archive: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zbuf.Bytes()), int64(zbuf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	zipNames := map[string]bool{}
	for _, zf := range zr.File {
		zipNames[zf.Name] = true
	}
	if !zipNames["feature.txt"] || !zipNames["README.md"] {
		t.Errorf("zip entries = %v", zipNames)
	}
	if err := repo.WriteArchive(ctx, f.r, f.dir, "main", "rar", io.Discard); err == nil {
		t.Error("unsupported archive format should fail")
	}
}

func TestSHA256ReadModels(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "sha256")
	if len(f.main2) != 64 {
		t.Fatalf("sha256 commit length = %d", len(f.main2))
	}
	branches, tags, err := repo.ListRefs(ctx, f.r, f.dir, "main")
	if err != nil || len(branches) != 2 || len(tags) != 1 {
		t.Fatalf("refs: %+v %+v %v", branches, tags, err)
	}
	if got, err := repo.ResolveCommit(ctx, f.r, f.dir, "main"); err != nil || got != f.main2 {
		t.Fatalf("ResolveCommit = %q, %v", got, err)
	}
	blob, err := repo.GetBlob(ctx, f.r, f.dir, "feature/x", "feature.txt", 0)
	if err != nil || blob.Content != "feature\n" {
		t.Fatalf("sha256 blob = %+v, %v", blob, err)
	}
	diff, err := repo.GetCommitDiff(ctx, f.r, f.dir, f.main2)
	if err != nil || !strings.Contains(diff.Patch, "README.md") {
		t.Fatalf("sha256 diff = %+v, %v", diff, err)
	}
}
