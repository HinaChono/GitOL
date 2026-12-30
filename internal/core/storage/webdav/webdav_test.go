package webdav_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/storagetest"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav/webdavtest"
)

func newAdapter(t *testing.T, srv *webdavtest.Server, user, pass string) *webdav.Backend {
	t.Helper()
	b, err := webdav.New(webdav.Config{URL: srv.URL, Username: user, Password: pass})
	if err != nil {
		t.Fatalf("webdav.New: %v", err)
	}
	return b
}

func TestWebDAVModesAndConformance(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		opts     webdavtest.Options
		wantTier storage.Tier
		wantMode storage.CoordMode
		wantCond bool
		wantDir  bool
		wantLock bool
	}{
		{"cas+lock", webdavtest.Options{ConditionalPut: true, ServerLock: true}, storage.TierFull, storage.ModeCAS, true, true, true},
		{"server-lock-only", webdavtest.Options{ConditionalPut: false, ServerLock: true}, storage.TierFull, storage.ModeServerLock, false, true, true},
		{"limited", webdavtest.Options{ConditionalPut: false, ServerLock: false}, storage.TierLimited, storage.ModeSingleWriter, false, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			opts.BasePath = "/dav"
			srv := webdavtest.NewServer(opts)
			defer srv.Close()
			b := newAdapter(t, srv, "", "")
			res, err := storage.Probe(ctx, b, storage.ProbeOptions{})
			if err != nil {
				t.Fatalf("Probe: %v", err)
			}
			if res.Tier != tc.wantTier || res.PreferredMode != tc.wantMode {
				t.Fatalf("tier/mode = %v/%v, want %v/%v", res.Tier, res.PreferredMode, tc.wantTier, tc.wantMode)
			}
			c := res.Capabilities
			if c.ConditionalPut != tc.wantCond || c.ExclusiveDir != tc.wantDir || c.ServerLock != tc.wantLock || !c.ReadAfterWrite {
				t.Fatalf("caps = %+v", c)
			}
			storagetest.RunConformance(t, b, res.Capabilities)
			for _, k := range srv.ObjectKeys() {
				if strings.HasPrefix(k, ".gitol-probe/") {
					t.Errorf("probe left object behind: %s", k)
				}
			}
		})
	}
}

func TestWebDAVBasicAuthAndErrors(t *testing.T) {
	ctx := context.Background()
	srv := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: true, AuthUser: "davuser", AuthPass: "davpass"})
	defer srv.Close()
	bad := newAdapter(t, srv, "davuser", "wrong")
	if _, err := bad.Stat(ctx, "x"); !errors.Is(err, storage.ErrUnauthorized) {
		t.Fatalf("Stat with bad auth err = %v, want ErrUnauthorized", err)
	}
	if _, err := bad.Put(ctx, "x", strings.NewReader("x"), 1, nil); !errors.Is(err, storage.ErrUnauthorized) {
		t.Fatalf("Put with bad auth err = %v, want ErrUnauthorized", err)
	}
	good := newAdapter(t, srv, "davuser", "davpass")
	if _, err := storage.Probe(ctx, good, storage.ProbeOptions{}); err != nil {
		t.Fatalf("Probe with auth: %v", err)
	}
}

func TestWebDAVNestedListAndSpecialNames(t *testing.T) {
	ctx := context.Background()
	srv := webdavtest.NewServer(webdavtest.Options{BasePath: "/storage/dav", ConditionalPut: true})
	defer srv.Close()
	b := newAdapter(t, srv, "", "")
	keys := []string{
		"repos/demo/state.json",
		"repos/demo/blobs/abc",
		"repos/demo/snapshots/000001-1a2b3c4d.json",
		"repos/other/state.json",
		"top file with spaces.txt",
		"unicode/文件.txt",
	}
	for _, k := range keys {
		if _, err := b.Put(ctx, k, strings.NewReader("v"), 1, nil); err != nil {
			t.Fatalf("Put %q: %v", k, err)
		}
	}
	for _, tc := range []struct {
		prefix string
		want   []string
	}{
		{"repos/demo/", []string{"repos/demo/blobs/abc", "repos/demo/snapshots/000001-1a2b3c4d.json", "repos/demo/state.json"}},
		{"repos/", []string{"repos/demo/blobs/abc", "repos/demo/snapshots/000001-1a2b3c4d.json", "repos/demo/state.json", "repos/other/state.json"}},
		{"repos/demo/blobs/", []string{"repos/demo/blobs/abc"}},
		{"", []string{"repos/demo/blobs/abc", "repos/demo/snapshots/000001-1a2b3c4d.json", "repos/demo/state.json", "repos/other/state.json", "top file with spaces.txt", "unicode/文件.txt"}},
	} {
		objs, err := storage.ListAll(ctx, b, tc.prefix)
		if err != nil {
			t.Fatalf("ListAll(%q): %v", tc.prefix, err)
		}
		got := make([]string, len(objs))
		for i, o := range objs {
			got[i] = o.Key
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("ListAll(%q) = %v, want %v", tc.prefix, got, tc.want)
		}
	}
	// Get unicode/space object and delete it
	rc, info, err := b.Get(ctx, "top file with spaces.txt")
	if err != nil || info.Size != 1 {
		t.Fatalf("Get special name: %v %+v", err, info)
	}
	rc.Close()
	if err := b.Delete(ctx, "top file with spaces.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Stat(ctx, "top file with spaces.txt"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat after delete = %v", err)
	}
}

func TestWebDAVServerLockTokenEnforcement(t *testing.T) {
	ctx := context.Background()
	srv := webdavtest.NewServer(webdavtest.Options{BasePath: "/dav", ConditionalPut: false, ServerLock: true})
	defer srv.Close()
	b := newAdapter(t, srv, "", "")
	if _, err := b.Put(ctx, "a.txt", strings.NewReader("one"), 3, nil); err != nil {
		t.Fatal(err)
	}
	tok, err := b.Lock(ctx, "a.txt", 30)
	if err != nil {
		t.Fatalf("Lock: %v", err)
	}
	// second locker in same adapter goes over HTTP and gets 423
	if _, err := b.Lock(ctx, "a.txt", 30); !errors.Is(err, storage.ErrLocked) {
		t.Fatalf("second Lock = %v, want ErrLocked", err)
	}
	if _, err := b.Put(ctx, "a.txt", strings.NewReader("two"), 3, nil); !errors.Is(err, storage.ErrLocked) {
		t.Fatalf("Put without token = %v, want ErrLocked", err)
	}
	if _, err := b.Put(ctx, "a.txt", strings.NewReader("two"), 3, &storage.Precondition{LockToken: "wrong"}); !errors.Is(err, storage.ErrLocked) {
		t.Fatalf("Put with wrong token = %v, want ErrLocked", err)
	}
	if _, err := b.Put(ctx, "a.txt", strings.NewReader("two"), 3, &storage.Precondition{LockToken: tok}); err != nil {
		t.Fatalf("Put with token: %v", err)
	}
	if err := b.RefreshLock(ctx, "a.txt", tok, 30); err != nil {
		t.Fatalf("RefreshLock: %v", err)
	}
	if err := b.Unlock(ctx, "a.txt", tok); err != nil {
		t.Fatalf("Unlock: %v", err)
	}
	if _, err := b.Put(ctx, "a.txt", strings.NewReader("three"), 5, nil); err != nil {
		t.Fatalf("Put after unlock: %v", err)
	}
}
