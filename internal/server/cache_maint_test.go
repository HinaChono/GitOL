package server

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/core/cache"
)

func writeCachedMirror(t *testing.T, layout *cache.Layout, storageID, owner, name string, bytes int, mod time.Time) string {
	t.Helper()
	dir := layout.MirrorDir(storageID, name)
	if err := os.MkdirAll(filepath.Join(dir, "objects"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "objects", "mirror.bin"), make([]byte, bytes), 0o600); err != nil {
		t.Fatal(err)
	}
	metaPath := layout.MetaFile(storageID, name)
	if err := cache.WriteMirrorMeta(metaPath, cache.MirrorMeta{Generation: 1, HeadSymbolic: "main", RefsHash: "abc"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(metaPath, mod, mod); err != nil {
		t.Fatal(err)
	}
	return dir
}

func newMaintApp(layout *cache.Layout, locks *RepoLocks, now time.Time) *App {
	return &App{
		cache: layout, locks: locks, now: func() time.Time { return now },
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func TestMaintainCacheEvictsLRUAndSkipsLockedAndActive(t *testing.T) {
	layout := cache.New(t.TempDir(), 100)
	if err := layout.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	dirC := writeCachedMirror(t, layout, "s", "o", "c", 60, now.Add(-3*time.Hour)) // oldest, locked
	dirA := writeCachedMirror(t, layout, "s", "o", "a", 60, now.Add(-2*time.Hour))
	dirB := writeCachedMirror(t, layout, "s", "o", "b", 60, now.Add(-1*time.Hour))
	if used := layout.UsedBytes(); used != 180 {
		t.Fatalf("used before = %d, want 180", used)
	}
	locks := NewRepoLocks()
	unlockC, ok := locks.TryLock("s", "", "c")
	if !ok {
		t.Fatal("failed to lock c")
	}
	app := newMaintApp(layout, locks, now)
	app.maintainCache("")
	if _, err := os.Stat(dirC); err != nil {
		t.Fatalf("locked mirror c was evicted: %v", err)
	}
	for _, d := range []string{dirA, dirB} {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Fatalf("LRU mirror %s should be evicted, stat err=%v", d, err)
		}
	}
	if used := layout.UsedBytes(); used > 100 {
		t.Fatalf("used after eviction = %d, want <= 100", used)
	}
	unlockC()

	// Active mirror exclusion: with only mirror c remaining and a low budget the
	// active mirror is never removed by its own request.
	layout2 := cache.New(t.TempDir(), 50)
	if err := layout2.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	active := writeCachedMirror(t, layout2, "s", "o", "active", 60, now)
	app2 := newMaintApp(layout2, NewRepoLocks(), now)
	app2.maintainCache(active)
	if _, err := os.Stat(active); err != nil {
		t.Fatalf("active mirror was evicted: %v", err)
	}
	// A later maintenance pass (after the throttle interval) without the active
	// exclusion evicts it once no operation holds its lock.
	app2.cacheMaintMu.Lock()
	app2.lastCacheMaint = time.Time{}
	app2.cacheMaintMu.Unlock()
	app2.maintainCache("")
	if _, err := os.Stat(active); !os.IsNotExist(err) {
		t.Fatalf("idle over-budget mirror should be evicted, stat err=%v", err)
	}
}
