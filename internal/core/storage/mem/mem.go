// Package mem provides a thread-safe in-memory storage.Backend used for tests.
// It can emulate conditional-write, exclusive-directory, server-lock and
// consistency capabilities via Options and inject faults via FailHook.
package mem

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HinaChono/GitOL/internal/core/storage"
)

type Options struct {
	ConditionalPut bool
	ExclusiveDir   bool
	ServerLock     bool
	ReadAfterWrite bool
	Multipart      bool
	Now            func() time.Time
}

// DefaultOptions returns a CAS-capable backend (conditional put + read-after-write).
func DefaultOptions() Options {
	return Options{ConditionalPut: true, ExclusiveDir: false, ServerLock: false, ReadAfterWrite: true, Multipart: false}
}

type object struct {
	data    []byte
	etag    string
	modTime time.Time
}

type lockState struct {
	token   string
	expires time.Time
}

type Backend struct {
	mu      sync.Mutex
	kind    string
	opts    Options
	objects map[string]*object
	dirs    map[string]bool
	locked  map[string]*lockState
	pending map[string]bool
	seq     uint64
	closed  bool
	// FailHook, when set, is invoked before an operation and may return an error.
	FailHook func(op, key string) error
	// GetCount counts Get calls (useful for cache reuse tests).
	GetCount int
	// LockTokenSeq generates lock tokens.
	lockSeq uint64
}

func New(opts Options) *Backend {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Backend{
		kind: "mem", opts: opts,
		objects: map[string]*object{}, dirs: map[string]bool{}, locked: map[string]*lockState{}, pending: map[string]bool{},
	}
}

// NewWithKind allows tests/other packages to simulate a backend kind name.
func NewWithKind(kind string, opts Options) *Backend {
	b := New(opts)
	b.kind = kind
	return b
}

func (b *Backend) Kind() string { return b.kind }

func (b *Backend) fail(op, key string) error {
	if b.FailHook != nil {
		return b.FailHook(op, key)
	}
	return nil
}

func (b *Backend) cloneInfo(key string, o *object) storage.ObjectInfo {
	return storage.ObjectInfo{Key: key, Size: int64(len(o.data)), ETag: o.etag, ModTime: o.modTime}
}

func (b *Backend) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.fail("stat", key); err != nil {
		return storage.ObjectInfo{}, err
	}
	o, ok := b.objects[key]
	if !ok {
		return storage.ObjectInfo{}, storage.ErrNotFound
	}
	return b.cloneInfo(key, o), nil
}

type readCloser struct {
	*bytes.Reader
}

func (readCloser) Close() error { return nil }

func (b *Backend) Get(ctx context.Context, key string) (io.ReadCloser, storage.ObjectInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.GetCount++
	if err := b.fail("get", key); err != nil {
		return nil, storage.ObjectInfo{}, err
	}
	o, ok := b.objects[key]
	if !ok {
		return nil, storage.ObjectInfo{}, storage.ErrNotFound
	}
	if b.pending[key] {
		delete(b.pending, key)
		return nil, storage.ObjectInfo{}, storage.ErrNotFound
	}
	cp := append([]byte(nil), o.data...)
	return readCloser{bytes.NewReader(cp)}, b.cloneInfo(key, o), nil
}

func (b *Backend) Put(ctx context.Context, key string, r io.Reader, size int64, pre *storage.Precondition) (storage.ObjectInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.fail("put", key); err != nil {
		return storage.ObjectInfo{}, err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return storage.ObjectInfo{}, err
	}
	if size >= 0 && int64(len(data)) != size {
		return storage.ObjectInfo{}, fmt.Errorf("size mismatch: declared %d got %d", size, len(data))
	}
	if pre != nil && b.opts.ConditionalPut {
		existing, exists := b.objects[key]
		if pre.IfNoneMatch == "*" && exists {
			return storage.ObjectInfo{}, storage.ErrPreconditionFailed
		}
		if pre.IfNoneMatch != "" && pre.IfNoneMatch != "*" && exists && existing.etag == storage.NormalizeETag(pre.IfNoneMatch) {
			return storage.ObjectInfo{}, storage.ErrPreconditionFailed
		}
		if pre.IfMatch != "" {
			if !exists || existing.etag != storage.NormalizeETag(pre.IfMatch) {
				return storage.ObjectInfo{}, storage.ErrPreconditionFailed
			}
		}
	}
	if pre != nil && pre.LockToken != "" || b.isLockedLocked(key) {
		ls := b.locked[key]
		if ls == nil || ls.token != preLockToken(pre) || b.now().After(ls.expires) {
			return storage.ObjectInfo{}, storage.ErrLocked
		}
	}
	b.seq++
	sum := sha256.Sum256(data)
	etag := fmt.Sprintf("%d-%s", b.seq, hex.EncodeToString(sum[:8]))
	o := &object{data: data, etag: etag, modTime: b.now()}
	b.objects[key] = o
	if b.opts.ReadAfterWrite {
		delete(b.pending, key)
	} else {
		b.pending[key] = true
	}
	return b.cloneInfo(key, o), nil
}

func preLockToken(pre *storage.Precondition) string {
	if pre == nil {
		return ""
	}
	return pre.LockToken
}

func (b *Backend) isLockedLocked(key string) bool {
	ls, ok := b.locked[key]
	if !ok {
		return false
	}
	if b.now().After(ls.expires) {
		delete(b.locked, key)
		return false
	}
	return true
}

func (b *Backend) now() time.Time { return b.opts.Now() }

func (b *Backend) Delete(ctx context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.fail("delete", key); err != nil {
		return err
	}
	delete(b.objects, key)
	delete(b.pending, key)
	return nil
}

func (b *Backend) List(ctx context.Context, prefix, cursor string) (storage.ListPage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.fail("list", prefix); err != nil {
		return storage.ListPage{}, err
	}
	keys := make([]string, 0)
	for k := range b.objects {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	// Simple cursor pagination for conformance tests: page size 3.
	const pageSize = 3
	start := 0
	if cursor != "" {
		if _, err := fmt.Sscanf(cursor, "%d", &start); err != nil {
			return storage.ListPage{}, storage.ErrPermanent
		}
	}
	objs := make([]storage.ObjectInfo, 0, pageSize)
	for i := start; i < len(keys) && i < start+pageSize; i++ {
		objs = append(objs, b.cloneInfo(keys[i], b.objects[keys[i]]))
	}
	next := ""
	if start+pageSize < len(keys) {
		next = fmt.Sprintf("%d", start+pageSize)
	}
	return storage.ListPage{Objects: objs, NextCursor: next}, nil
}

func (b *Backend) MkdirExclusive(ctx context.Context, prefix string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.fail("mkdir", prefix); err != nil {
		return err
	}
	if !b.opts.ExclusiveDir {
		return storage.ErrUnsupported
	}
	if b.dirs[prefix] {
		return storage.ErrAlreadyExists
	}
	b.dirs[prefix] = true
	return nil
}

func (b *Backend) siblingDirsLocked(prefix string) bool {
	for d := range b.dirs {
		if d == prefix {
			return true
		}
	}
	return false
}

func (b *Backend) Lock(ctx context.Context, key string, timeout time.Duration) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opts.ServerLock {
		return "", storage.ErrUnsupported
	}
	if b.isLockedLocked(key) {
		return "", storage.ErrLocked
	}
	b.lockSeq++
	token := fmt.Sprintf("mem-lock-%d", b.lockSeq)
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	b.locked[key] = &lockState{token: token, expires: b.now().Add(timeout)}
	return token, nil
}

func (b *Backend) RefreshLock(ctx context.Context, key, token string, timeout time.Duration) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opts.ServerLock {
		return storage.ErrUnsupported
	}
	ls, ok := b.locked[key]
	if !ok || ls.token != token || b.now().After(ls.expires) {
		return storage.ErrLocked
	}
	b.locked[key] = &lockState{token: token, expires: b.now().Add(timeout)}
	return nil
}

func (b *Backend) Unlock(ctx context.Context, key, token string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opts.ServerLock {
		return storage.ErrUnsupported
	}
	ls, ok := b.locked[key]
	if ok && ls.token == token {
		delete(b.locked, key)
	}
	return nil
}

// Test helpers

func (b *Backend) SetModTime(key string, t time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if o, ok := b.objects[key]; ok {
		o.modTime = t
	}
}

func (b *Backend) Keys() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, 0, len(b.objects))
	for k := range b.objects {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (b *Backend) Count(prefix string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for k := range b.objects {
		if strings.HasPrefix(k, prefix) {
			n++
		}
	}
	return n
}

func (b *Backend) ResetGetCount() {
	b.mu.Lock()
	b.GetCount = 0
	b.mu.Unlock()
}

// ListDir lists immediate children below prefix without walking all objects.
func (b *Backend) ListDir(ctx context.Context, prefix string) ([]storage.DirEntry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.fail("listdir", prefix); err != nil {
		return nil, err
	}
	prefix = strings.Trim(prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	children := map[string]bool{}
	for k := range b.objects {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		rest := strings.TrimPrefix(k, prefix)
		if rest == "" {
			continue
		}
		if idx := strings.IndexByte(rest, '/'); idx >= 0 {
			children[rest[:idx]] = true
		} else {
			children[rest] = false
		}
	}
	for d := range b.dirs {
		if d == strings.TrimSuffix(prefix, "/") || !strings.HasPrefix(d, prefix) {
			continue
		}
		rest := strings.TrimPrefix(d, prefix)
		if rest == "" {
			continue
		}
		if idx := strings.IndexByte(rest, '/'); idx >= 0 {
			children[rest[:idx]] = true
		} else if _, exists := children[rest]; !exists {
			children[rest] = true
		}
	}
	out := make([]storage.DirEntry, 0, len(children))
	for name, isDir := range children {
		out = append(out, storage.DirEntry{Name: name, IsDir: isDir})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
