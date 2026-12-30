package server_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/mem"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav/webdavtest"
	"github.com/HinaChono/GitOL/internal/server"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newTestClock() *testClock { return &testClock{t: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)} }
func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type smFixture struct {
	sm       *server.StorageManager
	cfgStore *config.Store
	cfgPath  string
	cachePth string
	loaded   *config.Config
	clk      *testClock
}

func newSMFixture(t *testing.T, clk *testClock, probeTimeout time.Duration) *smFixture {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "gitol.toml")
	cfg := config.Default()
	cfg.Server.DataDir = "./data"
	if err := config.SaveNew(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	store := &config.Store{Path: cfgPath}
	cachePath := filepath.Join(dir, "probe-cache.json")
	sm, err := server.NewStorageManager(loaded, store, cachePath, server.StorageManagerOptions{DefaultOwner: "gitol", Now: clk.Now, ProbeTimeout: probeTimeout})
	if err != nil {
		t.Fatal(err)
	}
	return &smFixture{sm: sm, cfgStore: store, cfgPath: cfgPath, cachePth: cachePath, loaded: loaded, clk: clk}
}

func TestStorageAddAttachProbeMaskingUpdateDelete(t *testing.T) {
	ctx := context.Background()
	clk := newTestClock()
	srv := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true, ServerLock: true, AuthUser: "davuser", AuthPass: "dav-pass-12345"})
	defer srv.Close()
	fx := newSMFixture(t, clk, 5*time.Second)

	view, err := fx.sm.Add(ctx, server.StorageInput{ID: "cas", Type: "webdav", URL: srv.URL, Username: "davuser", Password: "dav-pass-12345", Mode: "initialize", Description: "primary"})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if view.Coordination != "auto" || view.Probe.State != "verified" || view.Probe.Tier != "full" || view.Probe.Mode != "cas" {
		t.Fatalf("view = %+v", view)
	}
	if view.Probe.Capabilities == nil || !view.Probe.Capabilities.ConditionalPut {
		t.Fatalf("caps = %+v", view.Probe.Capabilities)
	}
	if _, ok := view.Config["password"]; ok || view.Config["has_password"] != true {
		t.Fatalf("masked config leaked or missing flag: %+v", view.Config)
	}
	mode, err := fx.sm.EnsureWritable(ctx, "cas")
	if err != nil || mode != storage.ModeCAS {
		t.Fatalf("EnsureWritable = %v, %v", mode, err)
	}
	// Manifest exists without owner binding.
	b, _ := fx.sm.Backend("cas")
	rc, _, err := b.Get(ctx, ".gitol/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	manifestBytes, _ := io.ReadAll(rc)
	rc.Close()
	if strings.Contains(string(manifestBytes), "owner") || !strings.Contains(string(manifestBytes), `"format_version":2`) {
		t.Fatalf("manifest = %s", manifestBytes)
	}

	// Duplicate ID and duplicate root rejected; another instance can attach.
	if _, err := fx.sm.Add(ctx, server.StorageInput{ID: "cas", Type: "webdav", URL: srv.URL, Username: "davuser", Password: "dav-pass-12345", Mode: "attach"}); !errors.Is(err, server.ErrStorageIDExists) {
		t.Fatalf("duplicate id err = %v", err)
	}
	if _, err := fx.sm.Add(ctx, server.StorageInput{ID: "cas-dup", Type: "webdav", URL: strings.TrimRight(srv.URL, "/") + "/", Username: "davuser", Password: "dav-pass-12345", Mode: "attach"}); !errors.Is(err, server.ErrStorageDuplicateRoot) {
		t.Fatalf("duplicate root err = %v", err)
	}
	fx2 := newSMFixture(t, clk, 5*time.Second)
	attach, err := fx2.sm.Add(ctx, server.StorageInput{ID: "attach", Type: "webdav", URL: srv.URL, Username: "davuser", Password: "dav-pass-12345", Mode: "attach"})
	if err != nil || attach.ID != "attach" || attach.Probe.State != "verified" {
		t.Fatalf("attach = %+v err=%v", attach, err)
	}

	// Probe cache survives restart (same cache file + config).
	fx3 := newSMFixture(t, clk, 5*time.Second)
	loadedCfg, err := config.Load(fx.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	fx3.sm, err = server.NewStorageManager(loadedCfg, &config.Store{Path: fx.cfgPath}, fx.cachePth, server.StorageManagerOptions{Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	v3, _ := fx3.sm.View(ctx, "cas")
	if v3.Probe.State != "verified" {
		t.Fatalf("probe cache not reused after restart: %+v", v3.Probe)
	}

	// Update without re-entering password keeps old secret and can still probe.
	desc := "renamed"
	patched, err := fx.sm.Update(ctx, "cas", server.StoragePatch{Description: &desc})
	if err != nil || patched.Description != "renamed" || patched.Config["has_password"] != true {
		t.Fatalf("update = %+v err=%v", patched, err)
	}
	raw, _ := fx.cfgStore.Raw()
	if len(raw.Storages) != 1 || raw.Storages[0].Password != "dav-pass-12345" {
		t.Fatalf("secret not preserved in raw config: %+v", raw.Storages)
	}
	// A wrong rotated password is rejected by the candidate probe and leaves config intact.
	wrongPass := "dav-pass-rotated-9"
	if _, err := fx.sm.Update(ctx, "cas", server.StoragePatch{Password: &wrongPass}); !errors.Is(err, server.ErrStorageUnauthorized) {
		t.Fatalf("wrong password update err = %v", err)
	}
	raw, _ = fx.cfgStore.Raw()
	if raw.Storages[0].Password != "dav-pass-12345" {
		t.Fatalf("rejected rotation changed stored secret: %q", raw.Storages[0].Password)
	}
	if _, err := fx.sm.ProbeSaved(ctx, "cas"); err != nil {
		t.Fatalf("probe saved after rejected rotation: %v", err)
	}

	// Delete refuses while repository objects exist, then removes local config only.
	if _, err := b.Put(ctx, "repos/sample/state.json", strings.NewReader("{}"), 2, nil); err != nil {
		t.Fatal(err)
	}
	if err := fx.sm.Delete(ctx, "cas"); !errors.Is(err, server.ErrStorageHasRepos) {
		t.Fatalf("delete with repos err = %v", err)
	}
	if err := b.Delete(ctx, "repos/sample/state.json"); err != nil {
		t.Fatal(err)
	}
	if err := fx.sm.Delete(ctx, "cas"); err != nil {
		t.Fatalf("delete empty: %v", err)
	}
	// Underlying cloud manifest was not deleted by local connection delete.
	if _, err := server.ReadManifest(ctx, b); err != nil {
		t.Fatalf("cloud manifest removed by local delete: %v", err)
	}
	if _, err := fx.sm.View(ctx, "cas"); !errors.Is(err, server.ErrStorageNotFound) {
		t.Fatalf("deleted storage still present: %v", err)
	}
}

func TestStorageLimitedModeAndSingleWriter(t *testing.T) {
	ctx := context.Background()
	srv := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav"}) // no CAS, no LOCK
	defer srv.Close()
	fx := newSMFixture(t, newTestClock(), 5*time.Second)
	if _, err := fx.sm.Add(ctx, server.StorageInput{ID: "lim", Type: "webdav", URL: srv.URL, Mode: "initialize", Coordination: "auto"}); !errors.Is(err, server.ErrStorageNotWritable) {
		t.Fatalf("limited auto add err = %v", err)
	}
	view, err := fx.sm.Add(ctx, server.StorageInput{ID: "lim", Type: "webdav", URL: srv.URL, Mode: "initialize", Coordination: "single-writer"})
	if err != nil || view.Probe.Mode != string(storage.ModeSingleWriter) {
		t.Fatalf("single-writer add = %+v err=%v", view, err)
	}
	mode, err := fx.sm.EnsureWritable(ctx, "lim")
	if err != nil || mode != storage.ModeSingleWriter {
		t.Fatalf("EnsureWritable = %v, %v", mode, err)
	}
}

func TestInitManifestOwnerlessAndResidue(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	b := mem.New(mem.DefaultOptions())
	m, err := server.InitManifest(ctx, b, storage.ModeSingleWriter, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := format.ValidateManifest(m); err != nil {
		t.Fatal(err)
	}
	if _, err := server.InitManifest(ctx, b, storage.ModeSingleWriter, now); !errors.Is(err, server.ErrStorageAlreadyInitialized) {
		t.Fatalf("re-init err = %v", err)
	}
	// Residue without manifest on single-writer backend (no exclusive dir).
	res := mem.New(mem.Options{ExclusiveDir: false})
	if _, err := res.Put(ctx, ".gitol/junk", strings.NewReader("x"), 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := server.InitManifest(ctx, res, storage.ModeSingleWriter, now); !errors.Is(err, server.ErrStorageIncomplete) {
		t.Fatalf("residue init err = %v", err)
	}
	// Future format version reports unsupported.
	fut := mem.New(mem.DefaultOptions())
	id, _ := format.NewRepoID()
	_ = id
	futM := format.Manifest{Schema: format.SchemaManifest, FormatVersion: 99, CreatedAt: now}
	data, _ := format.Marshal(futM)
	if _, err := fut.Put(ctx, ".gitol/manifest.json", strings.NewReader(string(data)), int64(len(data)), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := server.ReadManifest(ctx, fut); !errors.Is(err, server.ErrStorageFormatUnsupported) {
		t.Fatalf("future manifest err = %v", err)
	}
}

func TestRepoLocksSerialization(t *testing.T) {
	locks := server.NewRepoLocks()
	unlock, ok := locks.TryLock("dav", "alice", "demo")
	if !ok {
		t.Fatal("first TryLock failed")
	}
	if _, ok := locks.TryLock("dav", "alice", "demo"); ok {
		t.Fatal("second TryLock succeeded while locked")
	}
	done := make(chan struct{})
	go func() {
		u := locks.Lock("dav", "alice", "demo")
		u()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("Lock acquired before unlock")
	case <-time.After(20 * time.Millisecond):
	}
	unlock()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Lock did not unblock")
	}
	_ = http.StatusOK
}
