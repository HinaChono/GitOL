package cache_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/core/cache"
)

func TestLayoutDirsAndMeta(t *testing.T) {
	dir := t.TempDir()
	l := cache.New(dir, 1024)
	if err := l.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{l.GitDir, l.MetaDir, l.TmpDir, l.HooksDir, l.GitHome} {
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			t.Errorf("missing dir %s: %v", d, err)
		}
	}
	if l.MirrorDir("s3", "demo") != filepath.Join(dir, "git", "s3", "demo.git") {
		t.Errorf("MirrorDir = %q", l.MirrorDir("s3", "demo"))
	}
	if l.MetaFile("s3", "demo") != filepath.Join(dir, "meta", "s3", "demo.json") {
		t.Errorf("MetaFile = %q", l.MetaFile("s3", "demo"))
	}
	if _, ok := cache.ReadMirrorMeta(l.MetaFile("s3", "none")); ok {
		t.Error("missing meta should not be ok")
	}
	sp := "snapshots/000001-1a2b3c4d.json"
	m := cache.MirrorMeta{Generation: 1, Snapshot: &sp, HeadSymbolic: "main", RefsHash: "abc"}
	if err := cache.WriteMirrorMeta(l.MetaFile("s3", "demo"), m); err != nil {
		t.Fatal(err)
	}
	got, ok := cache.ReadMirrorMeta(l.MetaFile("s3", "demo"))
	if !ok || got.Generation != 1 || got.Snapshot == nil || *got.Snapshot != sp || got.HeadSymbolic != "main" || got.RefsHash != "abc" {
		t.Fatalf("ReadMirrorMeta = %+v %v", got, ok)
	}
	// corrupt meta is not ok
	os.WriteFile(l.MetaFile("s3", "demo"), []byte("{broken"), 0o600)
	if _, ok := cache.ReadMirrorMeta(l.MetaFile("s3", "demo")); ok {
		t.Error("corrupt meta should not be ok")
	}
}

func TestCleanTmpAndRebuild(t *testing.T) {
	l := cache.New(t.TempDir(), 0)
	_ = l.EnsureDirs()
	now := time.Now()
	oldFile := filepath.Join(l.TmpDir, "old")
	newFile := filepath.Join(l.TmpDir, "new")
	os.WriteFile(oldFile, []byte("x"), 0o600)
	os.WriteFile(newFile, []byte("x"), 0o600)
	old := now.Add(-2 * time.Hour)
	os.Chtimes(oldFile, old, old)
	if err := l.CleanTmp(time.Hour, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Error("old tmp file not removed")
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Error("new tmp file removed")
	}
	// Rebuild removes mirrors and meta
	os.MkdirAll(l.MirrorDir("s", "r"), 0o700)
	os.WriteFile(filepath.Join(l.MirrorDir("s", "r"), "f"), make([]byte, 10), 0o600)
	os.MkdirAll(filepath.Dir(l.MetaFile("s", "r")), 0o700)
	os.WriteFile(l.MetaFile("s", "r"), []byte("{}"), 0o600)
	if err := l.Rebuild(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(l.MirrorDir("s", "r")); !os.IsNotExist(err) {
		t.Error("mirror not removed by Rebuild")
	}
	if _, err := os.Stat(l.MetaFile("s", "r")); !os.IsNotExist(err) {
		t.Error("meta not removed by Rebuild")
	}
}

func TestEvictLRU(t *testing.T) {
	l := cache.New(t.TempDir(), 250)
	_ = l.EnsureDirs()
	now := time.Now()
	makeRepo := func(name string, size int, age time.Duration) string {
		mirror := l.MirrorDir("s", name)
		meta := l.MetaFile("s", name)
		os.MkdirAll(mirror, 0o700)
		os.MkdirAll(filepath.Dir(meta), 0o700)
		os.WriteFile(filepath.Join(mirror, "data"), make([]byte, size), 0o600)
		os.WriteFile(meta, []byte("{}"), 0o600)
		tm := now.Add(-age)
		os.Chtimes(meta, tm, tm)
		return mirror
	}
	mOld := makeRepo("old", 100, 3*time.Hour)
	mMid := makeRepo("mid", 100, 2*time.Hour)
	mNew := makeRepo("new", 100, 1*time.Hour)
	if used := l.UsedBytes(); used != 300 {
		t.Fatalf("UsedBytes = %d, want 300", used)
	}
	// Exclude oldest; used=300, max=250, need=1 → evict exactly one LRU mirror (mid).
	removed, err := l.EvictLRU(mOld, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0] != mMid {
		t.Fatalf("removed = %v, want [%s]", removed, mMid)
	}
	if _, err := os.Stat(mOld); err != nil {
		t.Error("excluded old mirror evicted")
	}
	if _, err := os.Stat(mNew); err != nil {
		t.Error("new mirror evicted")
	}
	if _, err := os.Stat(mMid); !os.IsNotExist(err) {
		t.Error("mid mirror should be evicted")
	}
	// Under limit → nothing removed.
	removed, _ = l.EvictLRU(mNew, 1)
	if len(removed) != 0 {
		t.Fatalf("unexpected eviction: %v", removed)
	}
	// Need=100 with used=200, max=250 → evict old (new excluded), leaving 100.
	removed, _ = l.EvictLRU(mNew, 100)
	if len(removed) != 1 || removed[0] != mOld {
		t.Fatalf("removed3 = %v, want old", removed)
	}
}
