package repo_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/core/cache"
	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/core/repo"
	"github.com/HinaChono/GitOL/internal/core/storage/mem"
)

type syncFixture struct {
	ctx       context.Context
	runner    *gitx.Runner
	layout    *cache.Layout
	backend   *mem.Backend
	state     *format.State
	snap      *format.Snapshot
	sourceDir string
	now       time.Time
}

func newSyncFixture(t *testing.T) *syncFixture {
	t.Helper()
	ctx := context.Background()
	layout := cache.New(t.TempDir(), 1<<20)
	if err := layout.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	if err := gitx.EnsureHooks(layout.HooksDir); err != nil {
		t.Fatal(err)
	}
	r, err := gitx.NewRunner("git", "2.40", layout.GitHome, layout.TmpDir)
	if err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	if _, _, err := r.Run(ctx, src, "init", "--quiet", "--initial-branch=main"); err != nil {
		t.Fatal(err)
	}
	must := func(args ...string) {
		if _, _, err := r.Run(ctx, src, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	must("config", "user.email", "t@example.com")
	must("config", "user.name", "Tester")
	os.WriteFile(filepath.Join(src, "README.md"), []byte("# Demo\n"), 0o600)
	os.MkdirAll(filepath.Join(src, "docs"), 0o700)
	os.WriteFile(filepath.Join(src, "docs", "a.txt"), []byte("hello\n"), 0o600)
	must("add", ".")
	must("commit", "-qm", "initial")
	// Copy source objects into a local bare mirror to build the snapshot.
	mirror := t.TempDir()
	if err := gitx.InitMirror(ctx, r, mirror, "sha1", "main", layout.HooksDir); err != nil {
		t.Fatal(err)
	}
	must("push", "--quiet", src, "main:refs/heads/main")
	if _, _, err := r.Run(ctx, src, "push", "--quiet", mirror, "main:refs/heads/main"); err != nil {
		t.Fatal(err)
	}
	refs, err := gitx.ListMirrorRefs(ctx, r, mirror)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := gitx.BuildSnapshotObjects(ctx, r, mirror, refs, format.ObjectFormatSHA1)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	st := format.NewState("aaaaaaaaaaaaaaaa", "alice", "demo", "desc", "main", "sha1", now)
	st.Generation = 1
	sp := format.SnapshotRelPath(1, "aabbccdd")
	st.Snapshot = &sp
	snap := &format.Snapshot{
		Schema: format.SchemaSnapshot, FormatVersion: format.FormatVersion, Generation: 1, CreatedAt: now,
		Writer: "inst_test", Reason: format.ReasonPush, Refs: refs, RefCommits: inv.RefCommits,
		CommitTrees: inv.CommitTrees, Objects: inv.Objects, Blobs: inv.Blobs,
	}
	b := mem.New(mem.DefaultOptions())
	put := func(key string, data []byte) {
		if _, err := b.Put(ctx, key, bytes.NewReader(data), int64(len(data)), nil); err != nil {
			t.Fatalf("put %s: %v", key, err)
		}
	}
	put(format.StateKey("demo"), mustJSON(t, st))
	put(format.SnapshotKey("demo", sp), mustJSON(t, snap))
	for _, o := range snap.Objects {
		loose, err := gitx.ReadLooseFile(mirror, o.OID)
		if err != nil {
			// If an object is stored compressed in the mirror, rebuild loose bytes from raw content.
			typ, data, rerr := gitx.ReadObject(ctx, r, mirror, o.OID)
			if rerr != nil {
				t.Fatalf("read %s: %v", o.OID, rerr)
			}
			oid, made, merr := gitx.MakeLooseObject(typ, data, "sha1")
			if merr != nil || oid != o.OID {
				t.Fatalf("make loose %s: %v", o.OID, merr)
			}
			loose = made
		}
		put(format.ObjectKey("demo", o.OID), loose)
	}
	for _, bl := range snap.Blobs {
		var out bytes.Buffer
		if err := gitx.StreamObject(ctx, r, mirror, "blob", bl.OID, &out); err != nil {
			t.Fatalf("stream blob %s: %v", bl.OID, err)
		}
		put(format.BlobKey("demo", bl.OID), out.Bytes())
	}
	for _, tree := range snap.TreeOIDs() {
		idx, err := gitx.TreeIndexForTree(ctx, r, mirror, tree, "sha1")
		if err != nil {
			t.Fatal(err)
		}
		put(format.TreeKey("demo", tree), mustJSON(t, idx))
	}
	return &syncFixture{ctx: ctx, runner: r, layout: layout, backend: b, state: &st, snap: snap, sourceDir: src, now: now}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSyncMirrorFromFlatCloudAndFastPath(t *testing.T) {
	f := newSyncFixture(t)
	opts := repo.SyncOptions{Runner: f.runner, Layout: f.layout, Backend: f.backend, StorageID: "mem", Name: "demo", State: f.state}
	if err := repo.SyncMirror(f.ctx, opts); err != nil {
		t.Fatal(err)
	}
	mirror := f.layout.MirrorDir("mem", "demo")
	refs, err := gitx.ListMirrorRefs(f.ctx, f.runner, mirror)
	if err != nil || refs["refs/heads/main"] != f.snap.Refs["refs/heads/main"] {
		t.Fatalf("refs = %v, %v", refs, err)
	}
	out, _, err := f.runner.Run(f.ctx, mirror, "show", "main:docs/a.txt")
	if err != nil || string(out) != "hello\n" {
		t.Fatalf("show = %q, %v", out, err)
	}
	// Fast path: marker matches so a second sync performs no storage reads.
	before := f.backend.GetCount
	if err := repo.SyncMirror(f.ctx, opts); err != nil {
		t.Fatal(err)
	}
	if f.backend.GetCount != before {
		t.Fatalf("fast path performed %d storage reads", f.backend.GetCount-before)
	}
	// Force rebuild and corrupt one object -> existing mirror must stay usable.
	f.backend.FailHook = func(op, key string) error {
		if op == "get" && key == format.ObjectKey("demo", f.snap.Objects[0].OID) {
			return os.ErrInvalid
		}
		return nil
	}
	opts.Force = true
	if err := repo.SyncMirror(f.ctx, opts); err == nil {
		t.Fatal("corrupt download unaccepted")
	}
	if !gitx.IsValidMirror(f.ctx, f.runner, mirror) {
		t.Fatal("failed forced sync destroyed existing mirror")
	}
}

func TestMaterializeMirrorRejectsCorruptBlob(t *testing.T) {
	f := newSyncFixture(t)
	// Corrupt blob stored raw content while keeping same size; OID check must fail.
	bl := f.snap.Blobs[0]
	key := format.BlobKey("demo", bl.OID)
	bad := bytes.Repeat([]byte("x"), int(bl.Size))
	if _, err := f.backend.Put(f.ctx, key, bytes.NewReader(bad), int64(len(bad)), nil); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "repo.git")
	if err := repo.MaterializeMirror(f.ctx, f.runner, f.layout.HooksDir, dest, f.backend, "demo", f.state); err == nil {
		t.Fatal("corrupt blob accepted")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("partial mirror left behind")
	}
}
