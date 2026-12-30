// Package storage defines GitOL's cloud storage backend abstraction and
// capability probing. Adapters implement Backend (and optionally Locker).
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

var (
	ErrNotFound           = errors.New("object not found")
	ErrAlreadyExists      = errors.New("resource already exists")
	ErrPreconditionFailed = errors.New("precondition failed")
	ErrLocked             = errors.New("resource is locked")
	ErrUnauthorized       = errors.New("storage authentication failed")
	ErrUnsupported        = errors.New("operation not supported by storage backend")
	ErrTransient          = errors.New("transient storage error")
	ErrPermanent          = errors.New("permanent storage error")
)

// ObjectInfo describes a stored object.
type ObjectInfo struct {
	Key     string
	Size    int64
	ETag    string // normalized: no weak prefix or quotes; empty means unavailable
	ModTime time.Time
}

// Precondition carries conditional-write and WebDAV lock-token headers.
type Precondition struct {
	IfMatch     string
	IfNoneMatch string
	LockToken   string
}

// Capabilities are verified by Probe (not blindly assumed from SDK metadata).
type Capabilities struct {
	ConditionalPut bool `json:"conditional_put"`
	ExclusiveDir   bool `json:"exclusive_dir"`
	ServerLock     bool `json:"server_lock"`
	ReadAfterWrite bool `json:"read_after_write"`
	Multipart      bool `json:"multipart"`
}

// ListPage is one page of recursive listing results.
type ListPage struct {
	Objects    []ObjectInfo
	NextCursor string
}

// CoordMode selects the multi-writer coordination protocol for a storage.
type CoordMode string

const (
	ModeCAS          CoordMode = "cas"
	ModeServerLock   CoordMode = "server-lock"
	ModeSingleWriter CoordMode = "single-writer"
)

// Tier is the probed storage capability tier.
type Tier string

const (
	TierFull    Tier = "full"
	TierLimited Tier = "limited"
)

// Backend is implemented by S3 and WebDAV adapters (and the in-memory test backend).
type Backend interface {
	Kind() string
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	Get(ctx context.Context, key string) (io.ReadCloser, ObjectInfo, error)
	Put(ctx context.Context, key string, r io.Reader, size int64, pre *Precondition) (ObjectInfo, error)
	Delete(ctx context.Context, key string) error
	List(ctx context.Context, prefix, cursor string) (ListPage, error)
	// MkdirExclusive atomically creates an exclusive directory/collection marker.
	// Returns ErrUnsupported if the backend cannot do this; ErrAlreadyExists if present.
	MkdirExclusive(ctx context.Context, prefix string) error
}

// DirEntry is one immediate child returned by DirLister.
type DirEntry struct {
	Name  string
	IsDir bool
}

// DirLister is optionally implemented by backends that can list the immediate
// children of a prefix without recursively walking the whole tree.
type DirLister interface {
	ListDir(ctx context.Context, prefix string) ([]DirEntry, error)
}

// Locker is implemented by backends supporting server-enforced exclusive locks
// (WebDAV LOCK/UNLOCK). Used in server-lock coordination mode.
type Locker interface {
	Lock(ctx context.Context, key string, timeout time.Duration) (token string, err error)
	RefreshLock(ctx context.Context, key, token string, timeout time.Duration) error
	Unlock(ctx context.Context, key, token string) error
}

// ConditionalDeleter is optionally implemented by backends that can attach a
// precondition (for example a WebDAV lock token in the If header) to Delete.
type ConditionalDeleter interface {
	DeletePrecondition(ctx context.Context, key string, pre *Precondition) error
}

// CollectionDeleter is optionally implemented by backends where MkdirExclusive
// creates a persistent collection marker that must be removed explicitly
// (WebDAV). DeleteCollection removes the collection and everything beneath it.
type CollectionDeleter interface {
	DeleteCollection(ctx context.Context, prefix string) error
}

// Gate enforces the storage write gate before mutating transactions.
type Gate interface {
	EnsureWritable(ctx context.Context, storageID string) (CoordMode, error)
}

// NormalizeETag strips weak markers and surrounding quotes for comparison.
func NormalizeETag(etag string) string {
	e := strings.TrimSpace(etag)
	e = strings.TrimPrefix(e, "W/")
	e = strings.Trim(e, `"`)
	return e
}

// ListAll recursively lists all objects under prefix, following pagination.
func ListAll(ctx context.Context, b Backend, prefix string) ([]ObjectInfo, error) {
	var out []ObjectInfo
	cursor := ""
	for {
		page, err := b.List(ctx, prefix, cursor)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Objects...)
		if page.NextCursor == "" {
			return out, nil
		}
		if page.NextCursor == cursor {
			return nil, fmt.Errorf("storage list cursor did not advance")
		}
		cursor = page.NextCursor
	}
}

// ModeForCapabilities returns the preferred coordination mode for capabilities.
// Full requires ConditionalPut (cas) or both ServerLock and ExclusiveDir (server-lock).
func ModeForCapabilities(caps Capabilities) (Tier, CoordMode) {
	if caps.ConditionalPut {
		return TierFull, ModeCAS
	}
	if caps.ServerLock && caps.ExclusiveDir {
		return TierFull, ModeServerLock
	}
	return TierLimited, ModeSingleWriter
}

// IsRetryable reports whether an error is transient/retryable.
func IsRetryable(err error) bool {
	return errors.Is(err, ErrTransient)
}

// WrapUnavailable wraps an adapter error with context while preserving errors.Is chains.
func WrapUnavailable(op, key string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s %q: %w", op, key, err)
}
