package instance

import (
	"os"
	"strings"
	"testing"
)

func TestPathsAndDirs(t *testing.T) {
	dir := t.TempDir()
	p := NewPaths(dir)
	if p.AuthFile != dir+"/auth.json" || p.ProbeCacheFile != dir+"/probe-cache.json" || p.CacheDir != dir+"/cache" {
		t.Fatalf("unexpected paths: %+v", p)
	}
	if err := EnsureDirs(p); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	for _, d := range []string{p.DataDir, p.CacheDir, p.HooksDir, p.TmpDir, p.TLSDir} {
		st, err := os.Stat(d)
		if err != nil || !st.IsDir() {
			t.Errorf("dir %s missing: %v", d, err)
		}
	}
}

func TestInstanceIDStable(t *testing.T) {
	p := NewPaths(t.TempDir())
	if err := EnsureDirs(p); err != nil {
		t.Fatal(err)
	}
	id1, err := LoadOrCreateInstanceID(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(id1, "inst_") || len(id1) < 20 {
		t.Fatalf("unexpected instance id %q", id1)
	}
	id2, _ := LoadOrCreateInstanceID(p)
	if id1 != id2 {
		t.Fatalf("instance id not stable: %q %q", id1, id2)
	}
}

func TestAcquireLockExclusive(t *testing.T) {
	p := NewPaths(t.TempDir())
	if err := EnsureDirs(p); err != nil {
		t.Fatal(err)
	}
	release, err := Acquire(p)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if _, err := Acquire(p); err == nil {
		t.Fatal("second Acquire should fail while first is held")
	}
	if err := release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	release2, err := Acquire(p)
	if err != nil {
		t.Fatalf("Acquire after release: %v", err)
	}
	_ = release2()
}
