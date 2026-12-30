package storage_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/mem"
)

func TestProbeModes(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		opts     mem.Options
		wantTier storage.Tier
		wantMode storage.CoordMode
		wantCond bool
		wantDir  bool
		wantLock bool
		wantRAW  bool
		wantWarn string
	}{
		{"cas-full", mem.Options{ConditionalPut: true, ReadAfterWrite: true}, storage.TierFull, storage.ModeCAS, true, false, false, true, ""},
		{"server-lock-full", mem.Options{ConditionalPut: false, ExclusiveDir: true, ServerLock: true, ReadAfterWrite: true}, storage.TierFull, storage.ModeServerLock, false, true, true, true, ""},
		{"limited", mem.Options{ConditionalPut: false, ReadAfterWrite: true}, storage.TierLimited, storage.ModeSingleWriter, false, false, false, true, "Limited"},
		{"eventual-read", mem.Options{ConditionalPut: true, ReadAfterWrite: false}, storage.TierFull, storage.ModeCAS, true, false, false, false, "read-after-write"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := mem.New(tc.opts)
			res, err := storage.Probe(ctx, b, storage.ProbeOptions{})
			if err != nil {
				t.Fatalf("Probe: %v", err)
			}
			if res.Tier != tc.wantTier || res.PreferredMode != tc.wantMode {
				t.Fatalf("tier/mode = %v/%v, want %v/%v", res.Tier, res.PreferredMode, tc.wantTier, tc.wantMode)
			}
			c := res.Capabilities
			if c.ConditionalPut != tc.wantCond || c.ExclusiveDir != tc.wantDir || c.ServerLock != tc.wantLock || c.ReadAfterWrite != tc.wantRAW {
				t.Fatalf("caps = %+v", c)
			}
			if tc.wantWarn != "" {
				joined := strings.Join(res.Warnings, " | ")
				if !strings.Contains(joined, tc.wantWarn) {
					t.Fatalf("warnings %q missing %q", joined, tc.wantWarn)
				}
			}
			for _, k := range b.Keys() {
				if strings.HasPrefix(k, ".gitol-probe/") {
					t.Errorf("probe left key behind: %s", k)
				}
			}
		})
	}
}

func TestProbeS3KindMultipartHint(t *testing.T) {
	b := mem.NewWithKind("s3", mem.DefaultOptions())
	res, err := storage.Probe(context.Background(), b, storage.ProbeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Capabilities.Multipart {
		t.Fatal("s3 kind should report multipart hint")
	}
}

func TestProbeCachePersistenceTTLAndFingerprint(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	path := t.TempDir() + "/probe-cache.json"
	c := storage.NewProbeCache(path, func() time.Time { return now })
	rec := storage.ProbeRecord{
		StorageID: "s3-home", Fingerprint: "fp1", ProbeVersion: storage.ProbeVersion,
		Capabilities: storage.Capabilities{ConditionalPut: true}, Tier: storage.TierFull, PreferredMode: storage.ModeCAS,
		ProbedAt: now, ExpiresAt: now.Add(storage.ProbeCacheTTL),
	}
	if err := c.Put(rec); err != nil {
		t.Fatal(err)
	}
	if got, ok := c.Get("s3-home", "fp1"); !ok || got.Tier != storage.TierFull {
		t.Fatalf("Get valid = %+v %v", got, ok)
	}
	if _, ok := c.Get("s3-home", "other-fp"); ok {
		t.Fatal("fingerprint mismatch must be unverified")
	}
	bad := rec
	bad.ProbeVersion = storage.ProbeVersion + 1
	_ = c.Put(bad)
	if _, ok := c.Get("s3-home", "fp1"); ok {
		t.Fatal("probe version mismatch must be unverified")
	}
	_ = c.Put(rec)
	now = now.Add(storage.ProbeCacheTTL + time.Second)
	if _, ok := c.Get("s3-home", "fp1"); ok {
		t.Fatal("expired record must be unverified")
	}
	// Reload from disk (still unexpired check uses its own now).
	now = rec.ProbedAt.Add(time.Hour)
	reloaded := storage.NewProbeCache(path, func() time.Time { return now })
	if got, ok := reloaded.Get("s3-home", "fp1"); !ok || got.StorageID != "s3-home" {
		t.Fatalf("reloaded Get = %+v %v", got, ok)
	}
	if err := reloaded.Delete("s3-home"); err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.Get("s3-home", "fp1"); ok {
		t.Fatal("deleted record still valid")
	}
	// Corrupt file => empty cache, no panic.
	if err := osWriteFile(path, []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	corrupt := storage.NewProbeCache(path, func() time.Time { return now })
	if _, ok := corrupt.Get("s3-home", "fp1"); ok {
		t.Fatal("corrupt cache should be empty")
	}
}

func TestModeForCapabilities(t *testing.T) {
	tier, mode := storage.ModeForCapabilities(storage.Capabilities{ConditionalPut: true, ServerLock: true, ExclusiveDir: true})
	if tier != storage.TierFull || mode != storage.ModeCAS {
		t.Fatalf("CAS should be preferred: %v %v", tier, mode)
	}
	tier, mode = storage.ModeForCapabilities(storage.Capabilities{ServerLock: true, ExclusiveDir: true})
	if tier != storage.TierFull || mode != storage.ModeServerLock {
		t.Fatalf("server-lock full: %v %v", tier, mode)
	}
	tier, mode = storage.ModeForCapabilities(storage.Capabilities{ServerLock: true})
	if tier != storage.TierLimited || mode != storage.ModeSingleWriter {
		t.Fatalf("missing MKCOL must be limited: %v %v", tier, mode)
	}
}

func TestNormalizeETag(t *testing.T) {
	for in, want := range map[string]string{`"abc"`: "abc", `W/"abc"`: "abc", `  "abc" `: "abc", "": ""} {
		if got := storage.NormalizeETag(in); got != want {
			t.Errorf("NormalizeETag(%q) = %q, want %q", in, got, want)
		}
	}
}
