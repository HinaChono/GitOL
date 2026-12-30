// Package storagetest contains the reusable backend conformance test suite.
package storagetest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"sort"
	"strings"
	"testing"

	"github.com/HinaChono/GitOL/internal/core/storage"
)

// RunConformance executes generic CRUD/list/pagination/precondition checks.
func RunConformance(t *testing.T, b storage.Backend, caps storage.Capabilities) {
	t.Helper()
	ctx := context.Background()
	rb := make([]byte, 4)
	_, _ = rand.Read(rb)
	id := hex.EncodeToString(rb)
	prefix := "conformance-" + id + "/"
	otherDir := "other-" + id + "/"
	cleanupPrefix := func(p string) {
		objs, err := storage.ListAll(context.Background(), b, p)
		if err == nil {
			for _, o := range objs {
				_ = b.Delete(context.Background(), o.Key)
			}
		}
	}
	defer cleanupPrefix(prefix)
	defer cleanupPrefix(otherDir)
	put := func(key, val string, pre *storage.Precondition) (storage.ObjectInfo, error) {
		return b.Put(ctx, key, strings.NewReader(val), int64(len(val)), pre)
	}
	if _, err := b.Stat(ctx, prefix+"missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat missing err = %v, want ErrNotFound", err)
	}
	if _, _, err := b.Get(ctx, prefix+"missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get missing err = %v, want ErrNotFound", err)
	}
	info, err := put(prefix+"a.txt", "hello", nil)
	if err != nil {
		t.Fatalf("Put a: %v", err)
	}
	if info.Key != prefix+"a.txt" || info.Size != 5 || info.ETag == "" {
		t.Fatalf("Put info = %+v", info)
	}
	rc, _, err := b.Get(ctx, prefix+"a.txt")
	if err != nil {
		t.Fatalf("Get a: %v", err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if string(data) != "hello" {
		t.Fatalf("Get content = %q", data)
	}
	info, err = put(prefix+"a.txt", "world!", nil)
	if err != nil {
		t.Fatalf("Put overwrite: %v", err)
	}
	if info.Size != 6 {
		t.Fatalf("overwrite size = %d", info.Size)
	}
	if caps.ConditionalPut {
		if _, err := put(prefix+"a.txt", "x", &storage.Precondition{IfNoneMatch: "*"}); !errors.Is(err, storage.ErrPreconditionFailed) {
			t.Fatalf("If-None-Match on existing err = %v", err)
		}
		if _, err := put(prefix+"a.txt", "x", &storage.Precondition{IfMatch: "wrong"}); !errors.Is(err, storage.ErrPreconditionFailed) {
			t.Fatalf("If-Match wrong err = %v", err)
		}
		cur, _ := b.Stat(ctx, prefix+"a.txt")
		if _, err := put(prefix+"a.txt", "final", &storage.Precondition{IfMatch: cur.ETag}); err != nil {
			t.Fatalf("If-Match correct: %v", err)
		}
		if _, err := put(prefix+"new.txt", "n", &storage.Precondition{IfNoneMatch: "*"}); err != nil {
			t.Fatalf("If-None-Match new: %v", err)
		}
	}
	for i := 0; i < 7; i++ {
		if _, err := put(prefix+"many/"+string(rune('a'+i))+".txt", "v", nil); err != nil {
			t.Fatalf("Put many: %v", err)
		}
	}
	all, err := storage.ListAll(ctx, b, prefix)
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	var keys []string
	for _, o := range all {
		keys = append(keys, o.Key)
	}
	sort.Strings(keys)
	wantCount := 9
	if !caps.ConditionalPut {
		// new.txt not created
		wantCount = 8
	}
	if len(keys) != wantCount {
		t.Fatalf("listed %d keys (%v), want %d", len(keys), keys, wantCount)
	}
	// Prefix filtering must not leak unrelated objects.
	if _, err := put(otherDir+"x.txt", "x", nil); err != nil {
		t.Fatal(err)
	}
	all, _ = storage.ListAll(ctx, b, prefix)
	for _, o := range all {
		if !strings.HasPrefix(o.Key, prefix) {
			t.Fatalf("List prefix leaked key %q", o.Key)
		}
	}
	if err := b.Delete(ctx, prefix+"a.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := b.Stat(ctx, prefix+"a.txt"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat after delete err = %v", err)
	}
	if caps.ExclusiveDir {
		dir := prefix + "dclaim"
		if err := b.MkdirExclusive(ctx, dir); err != nil {
			t.Fatalf("MkdirExclusive: %v", err)
		}
		if err := b.MkdirExclusive(ctx, dir); !errors.Is(err, storage.ErrAlreadyExists) {
			t.Fatalf("second MkdirExclusive err = %v, want ErrAlreadyExists", err)
		}
		// Marker content must survive a repeated MKCOL.
		if _, err := put(dir+"/marker", "keep", nil); err != nil {
			t.Fatal(err)
		}
		_ = b.MkdirExclusive(ctx, dir)
		rc, _, err := b.Get(ctx, dir+"/marker")
		if err != nil {
			t.Fatalf("marker lost after repeated MKCOL: %v", err)
		}
		d, _ := io.ReadAll(rc)
		rc.Close()
		if !bytes.Equal(d, []byte("keep")) {
			t.Fatalf("marker changed: %q", d)
		}
	}
	if caps.ServerLock {
		locker, ok := b.(storage.Locker)
		if !ok {
			t.Fatalf("caps.ServerLock true but backend does not implement Locker")
		}
		key := prefix + "locked.txt"
		if _, err := put(key, "v", nil); err != nil {
			t.Fatal(err)
		}
		tok, err := locker.Lock(ctx, key, 0)
		if err != nil {
			t.Fatalf("Lock: %v", err)
		}
		if _, err := locker.Lock(ctx, key, 0); !errors.Is(err, storage.ErrLocked) {
			t.Fatalf("second Lock err = %v, want ErrLocked", err)
		}
		if _, err := put(key, "v2", nil); err == nil {
			t.Fatal("Put on locked key without token must fail")
		}
		if _, err := put(key, "v2", &storage.Precondition{LockToken: "wrong"}); err == nil {
			t.Fatal("Put with wrong lock token must fail")
		}
		if _, err := put(key, "v2", &storage.Precondition{LockToken: tok}); err != nil {
			t.Fatalf("Put with lock token: %v", err)
		}
		if err := locker.RefreshLock(ctx, key, tok, 0); err != nil {
			t.Fatalf("RefreshLock: %v", err)
		}
		if err := locker.Unlock(ctx, key, tok); err != nil {
			t.Fatalf("Unlock: %v", err)
		}
		if _, err := put(key, "v3", nil); err != nil {
			t.Fatalf("Put after unlock: %v", err)
		}
	}
}
