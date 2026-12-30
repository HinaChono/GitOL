package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/mem"
)

type countingGetter struct {
	storage.Backend
	gets map[string]int
	keys []string
}

func (c *countingGetter) Get(ctx context.Context, key string) (io.ReadCloser, storage.ObjectInfo, error) {
	r, info, err := c.Backend.Get(ctx, key)
	if err == nil {
		c.gets[key]++
		c.keys = append(c.keys, key)
	}
	return r, info, err
}

func TestCloudBrowseFetchesOnlyTreeIndexAndSingleBlob(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	runner, err := gitx.NewRunner("git", "2.40", filepath.Join(base, "home"), filepath.Join(base, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(base, "hooks")
	os.MkdirAll(hooks, 0o700)
	if err := gitx.EnsureHooks(hooks); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(base, "src")
	if _, _, err := runner.Run(ctx, base, "init", "--quiet", "--initial-branch=main", src); err != nil {
		t.Fatal(err)
	}
	mustRun := func(args ...string) {
		t.Helper()
		if _, _, err := runner.Run(ctx, src, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	mustRun("config", "user.email", "t@example.test")
	mustRun("config", "user.name", "Tester")
	os.WriteFile(filepath.Join(src, "zeta.txt"), []byte("zeta\n"), 0o600)
	os.WriteFile(filepath.Join(src, "Alpha.txt"), []byte("alpha\n"), 0o600)
	os.MkdirAll(filepath.Join(src, "docs"), 0o700)
	os.WriteFile(filepath.Join(src, "docs", "a.txt"), []byte("hello world\n"), 0o600)
	os.WriteFile(filepath.Join(src, "docs", "b.txt"), []byte("other\n"), 0o600)
	os.WriteFile(filepath.Join(src, "README.md"), []byte("# Demo\n"), 0o600)
	mustRun("add", ".")
	mustRun("commit", "-qm", "init")

	refs, err := gitx.ListMirrorRefs(ctx, runner, src)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := gitx.BuildSnapshotObjects(ctx, runner, src, refs, format.ObjectFormatSHA1)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	st := format.NewState("abcdefabcdefabcd", "alice", "demo", "desc", "main", "sha1", now)
	st.Generation = 1
	sp := format.SnapshotRelPath(1, "01020304")
	st.Snapshot = &sp
	snap := &format.Snapshot{
		Schema: format.SchemaSnapshot, FormatVersion: format.FormatVersion, Generation: 1, CreatedAt: now,
		Writer: "inst_test", Reason: format.ReasonPush, Refs: refs, RefCommits: inv.RefCommits,
		CommitTrees: inv.CommitTrees, Objects: inv.Objects, Blobs: inv.Blobs,
	}
	inner := mem.New(mem.DefaultOptions())
	put := func(key string, data []byte) {
		t.Helper()
		if _, err := inner.Put(ctx, key, bytes.NewReader(data), int64(len(data)), nil); err != nil {
			t.Fatalf("put %s: %v", key, err)
		}
	}
	jsonBytes := func(v any) []byte {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	put(format.StateKey("demo"), jsonBytes(st))
	put(format.SnapshotKey("demo", sp), jsonBytes(snap))
	for _, o := range snap.Objects {
		typ, data, rerr := gitx.ReadObject(ctx, runner, src, o.OID)
		if rerr != nil {
			t.Fatal(rerr)
		}
		oid, loose, merr := gitx.MakeLooseObject(typ, data, "sha1")
		if merr != nil || oid != o.OID {
			t.Fatalf("loose %s: %v", o.OID, merr)
		}
		put(format.ObjectKey("demo", o.OID), loose)
	}
	for _, bl := range snap.Blobs {
		var buf bytes.Buffer
		if err := gitx.StreamObject(ctx, runner, src, "blob", bl.OID, &buf); err != nil {
			t.Fatal(err)
		}
		put(format.BlobKey("demo", bl.OID), buf.Bytes())
	}
	for _, tree := range snap.TreeOIDs() {
		idx, terr := gitx.TreeIndexForTree(ctx, runner, src, tree, "sha1")
		if terr != nil {
			t.Fatal(terr)
		}
		put(format.TreeKey("demo", tree), jsonBytes(idx))
	}
	// Unreachable objects exist in the same cloud repo; browsing must never fetch them.
	put(format.BlobKey("demo", strings.Repeat("9", 40)), []byte("unreachable"))
	put(format.BlobKey("demo", "unused-file"), []byte("unused"))

	cg := &countingGetter{Backend: inner, gets: map[string]int{}}
	entry := &storageEntry{id: "mem", backend: cg, resolved: config.ResolvedStorage{ID: "mem", Type: "webdav", Coordination: "auto"}}
	sm := &StorageManager{entries: map[string]*storageEntry{"mem": entry}}
	app := &App{sm: sm}
	meta := &LocalRepoMeta{Schema: localRepoSchema, RepoID: st.RepoID, Owner: "alice", Name: "demo", DefaultBranch: "main", ObjectFormat: "sha1"}

	// Tree listing: fetch state, snapshot, tree JSON and commit object only.
	tr, err := app.cloudTreeResponse(ctx, meta, "mem", "main", "")
	if err != nil {
		t.Fatalf("cloud tree: %v", err)
	}
	names := make([]string, 0, len(tr.Entries))
	for _, e := range tr.Entries {
		names = append(names, e.Name)
	}
	wantNames := "docs,Alpha.txt,README.md,zeta.txt"
	if strings.Join(names, ",") != wantNames {
		t.Fatalf("tree order = %v, want %s", names, wantNames)
	}
	blobGets := 0
	for key := range cg.gets {
		if strings.Contains(key, "/blobs/") {
			blobGets++
		}
		if !(strings.HasSuffix(key, "/state.json") || strings.Contains(key, "/snapshots/") || strings.Contains(key, "/trees/") || strings.Contains(key, "/objects/") || strings.Contains(key, "/blobs/")) {
			t.Fatalf("browse fetched unexpected key %s", key)
		}
	}
	if blobGets != 0 {
		t.Fatalf("tree listing fetched %d blobs, want 0 (keys=%v)", blobGets, cg.keys)
	}
	if cg.gets[format.TreeKey("demo", snap.CommitTrees[refs["refs/heads/main"]])] != 1 {
		t.Fatalf("tree listing did not fetch tree index exactly once: %v", cg.keys)
	}

	// Opening one file: fetch only that blob (+ tree index), never other blobs.
	cg.gets = map[string]int{}
	cg.keys = nil
	blob, err := app.cloudBlobResponse(ctx, meta, "mem", "main", "docs/a.txt")
	if err != nil {
		t.Fatalf("cloud blob: %v", err)
	}
	if blob.Content != "hello world\n" || blob.Size != 12 {
		t.Fatalf("blob = %+v", blob)
	}
	fetchedBlobKeys := []string{}
	for key := range cg.gets {
		if strings.Contains(key, "/blobs/") {
			fetchedBlobKeys = append(fetchedBlobKeys, key)
		}
	}
	if len(fetchedBlobKeys) != 1 {
		t.Fatalf("single blob request fetched %d blobs: %v", len(fetchedBlobKeys), fetchedBlobKeys)
	}
	if cg.gets[format.BlobKey("demo", strings.Repeat("9", 40))] != 0 || cg.gets[format.BlobKey("demo", "unused-file")] != 0 {
		t.Fatalf("unreachable blob fetched: %v", cg.keys)
	}
}
