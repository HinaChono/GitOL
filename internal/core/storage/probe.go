package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// ProbeVersion increments whenever probe logic changes; cached results with a
// different version are treated as unverified.
const ProbeVersion = 1

// ProbeResult is the verified capability set and derived tier/mode.
type ProbeResult struct {
	Capabilities  Capabilities `json:"capabilities"`
	Tier          Tier         `json:"tier"`
	PreferredMode CoordMode    `json:"preferred_mode"`
	Warnings      []string     `json:"warnings,omitempty"`
}

// ProbeOptions adjusts optional probe steps.
type ProbeOptions struct {
	// LargeUpload runs a >16MiB multipart/streaming upload capability test.
	LargeUpload bool
	// SkipCleanup leaves the probe prefix for debugging (tests).
	SkipCleanup bool
}

// Probe verifies a backend's capabilities with real operations (including
// negative tests), then cleans up its temporary .gitol-probe/<id>/ prefix.
func Probe(ctx context.Context, b Backend, opts ProbeOptions) (ProbeResult, error) {
	randID, err := randomHex(8)
	if err != nil {
		return ProbeResult{}, err
	}
	prefix := ".gitol-probe/" + randID + "/"
	cleanup := func() {
		if opts.SkipCleanup {
			return
		}
		cctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		objs, err := ListAll(cctx, b, prefix)
		if err == nil {
			for _, o := range objs {
				_ = b.Delete(cctx, o.Key)
			}
		}
	}
	defer cleanup()

	res := ProbeResult{Capabilities: Capabilities{Multipart: b.Kind() == "s3"}}
	var warnings []string

	// Step 1: basic put/get/stat/list/delete + read-after-write.
	baseKey := prefix + "basic.txt"
	baseVal := []byte("gitol-probe-" + randID)
	if _, err := b.Put(ctx, baseKey, bytes.NewReader(baseVal), int64(len(baseVal)), nil); err != nil {
		return ProbeResult{}, WrapUnavailable("probe basic put", baseKey, err)
	}
	var got []byte
	rawOK := false
	readAfterWrite := true
	var lastGetErr error
	for attempt := 0; attempt < 5; attempt++ {
		rc, _, gerr := b.Get(ctx, baseKey)
		if gerr != nil {
			if errors.Is(gerr, ErrNotFound) {
				readAfterWrite = false
				lastGetErr = gerr
				time.Sleep(20 * time.Millisecond)
				continue
			}
			return ProbeResult{}, WrapUnavailable("probe basic get", baseKey, gerr)
		}
		got, lastGetErr = io.ReadAll(rc)
		rc.Close()
		if lastGetErr == nil {
			rawOK = true
			break
		}
	}
	if !rawOK {
		if lastGetErr != nil {
			return ProbeResult{}, WrapUnavailable("probe basic read", baseKey, lastGetErr)
		}
		return ProbeResult{}, fmt.Errorf("probe basic read: object %q could not be read", baseKey)
	}
	res.Capabilities.ReadAfterWrite = readAfterWrite && bytes.Equal(got, baseVal)
	if !res.Capabilities.ReadAfterWrite {
		warnings = append(warnings, "read-after-write consistency was not observed immediately after Put; fetch operations may require retries on eventually consistent storage")
	}
	// Ensure subsequent steps see the object (eventually consistent stores).
	if !readAfterWrite {
		for attempt := 0; attempt < 5; attempt++ {
			if _, err := b.Stat(ctx, baseKey); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if _, err := b.Stat(ctx, baseKey); err != nil {
		return ProbeResult{}, WrapUnavailable("probe basic stat", baseKey, err)
	}
	listed, err := ListAll(ctx, b, prefix)
	if err != nil {
		return ProbeResult{}, WrapUnavailable("probe basic list", prefix, err)
	}
	found := false
	for _, o := range listed {
		if o.Key == baseKey {
			found = true
			break
		}
	}
	if !found {
		return ProbeResult{}, fmt.Errorf("probe list: object %q not listed", baseKey)
	}

	// Step 2: conditional creates/updates (negative + positive).
	res.Capabilities.ConditionalPut = probeConditional(ctx, b, prefix)

	// Step 3: exclusive directory claims (WebDAV MKCOL).
	res.Capabilities.ExclusiveDir = probeExclusiveDir(ctx, b, prefix)

	// Step 4: server-enforced exclusive locks (WebDAV LOCK).
	res.Capabilities.ServerLock = probeServerLock(ctx, b, prefix)

	// Optional large upload sanity check (>16MiB). Does not gate Full tier.
	if opts.LargeUpload {
		bigKey := prefix + "large.bin"
		big := bytes.Repeat([]byte("g"), 17*1024*1024)
		if _, err := b.Put(ctx, bigKey, bytes.NewReader(big), int64(len(big)), nil); err == nil {
			res.Capabilities.Multipart = true
			_ = b.Delete(ctx, bigKey)
		} else {
			warnings = append(warnings, fmt.Sprintf("large upload probe failed (%v); large files may fail on this storage", err))
		}
	}

	res.Tier, res.PreferredMode = ModeForCapabilities(res.Capabilities)
	if res.Tier == TierLimited {
		warnings = append(warnings, "storage is Limited: neither verified conditional writes nor (exclusive MKCOL + server LOCK) are available; multi-writer mode requires explicit coordination=\"single-writer\"")
	}
	res.Warnings = warnings
	return res, nil
}

func probeConditional(ctx context.Context, b Backend, prefix string) bool {
	key := prefix + "cond.txt"
	v1 := []byte("one")
	v2 := []byte("two")
	pre := func(ifMatch, ifNone string) *Precondition {
		if ifMatch == "" && ifNone == "" {
			return nil
		}
		return &Precondition{IfMatch: ifMatch, IfNoneMatch: ifNone}
	}
	if _, err := b.Put(ctx, key, bytes.NewReader(v1), int64(len(v1)), pre("", "*")); err != nil {
		return false
	}
	if _, err := b.Put(ctx, key, bytes.NewReader(v1), int64(len(v1)), pre("", "*")); err == nil {
		return false
	} else if !errors.Is(err, ErrPreconditionFailed) {
		// Any rejection still means the server did not accept a duplicate create,
		// but only ErrPreconditionFailed indicates conditional semantics.
		// Fall through to the ETag check below; a server that fails with another
		// error for duplicate create cannot pass If-Match tests.
		_ = err
	}
	info, err := b.Stat(ctx, key)
	if err != nil || info.ETag == "" {
		return false
	}
	if _, err := b.Put(ctx, key, bytes.NewReader(v2), int64(len(v2)), pre("definitely-wrong-etag", "")); err == nil {
		return false
	}
	if _, err := b.Put(ctx, key, bytes.NewReader(v2), int64(len(v2)), pre(info.ETag, "")); err != nil {
		return false
	}
	got, ok := probeReadWithRetry(ctx, b, key)
	if !ok || !bytes.Equal(got, v2) {
		return false
	}
	// A second conditional create with a new key also verifies create semantics
	// were not a fluke; the second key must fail If-None-Match.
	key2 := prefix + "cond2.txt"
	if _, err := b.Put(ctx, key2, bytes.NewReader(v1), int64(len(v1)), pre("", "*")); err != nil {
		return false
	}
	if _, err := b.Put(ctx, key2, bytes.NewReader(v2), int64(len(v2)), pre("", "*")); err == nil {
		return false
	}
	return true
}

func probeExclusiveDir(ctx context.Context, b Backend, prefix string) bool {
	dir := prefix + "claimdir"
	if err := b.MkdirExclusive(ctx, dir); err != nil {
		return false
	}
	if err := b.MkdirExclusive(ctx, dir); !errors.Is(err, ErrAlreadyExists) {
		return false
	}
	marker := dir + "/marker.txt"
	val := []byte("keep-me")
	if _, err := b.Put(ctx, marker, bytes.NewReader(val), int64(len(val)), nil); err != nil {
		return false
	}
	if err := b.MkdirExclusive(ctx, dir); !errors.Is(err, ErrAlreadyExists) {
		return false
	}
	rc, _, err := b.Get(ctx, marker)
	if err != nil {
		return false
	}
	got, err := io.ReadAll(rc)
	rc.Close()
	if err != nil || !bytes.Equal(got, val) {
		return false
	}
	_ = b.Delete(ctx, marker)
	return true
}

func probeServerLock(ctx context.Context, b Backend, prefix string) bool {
	locker, ok := b.(Locker)
	if !ok {
		return false
	}
	key := prefix + "lockobj.txt"
	val := []byte("lock-probe")
	if _, err := b.Put(ctx, key, bytes.NewReader(val), int64(len(val)), nil); err != nil {
		return false
	}
	token, err := locker.Lock(ctx, key, 30*time.Second)
	if err != nil || token == "" {
		return false
	}
	unlocked := false
	defer func() {
		if !unlocked {
			_ = locker.Unlock(context.Background(), key, token)
		}
	}()
	if _, err := locker.Lock(ctx, key, 30*time.Second); !errors.Is(err, ErrLocked) {
		return false
	}
	// Without a token, the PUT must be rejected while the lock is held.
	if _, err := b.Put(ctx, key, bytes.NewReader(val), int64(len(val)), nil); err == nil {
		return false
	}
	// Wrong token must be rejected.
	if _, err := b.Put(ctx, key, bytes.NewReader(val), int64(len(val)), &Precondition{LockToken: "wrong-token"}); err == nil {
		return false
	}
	// Correct token must succeed.
	if _, err := b.Put(ctx, key, bytes.NewReader(val), int64(len(val)), &Precondition{LockToken: token}); err != nil {
		return false
	}
	if err := locker.RefreshLock(ctx, key, token, 30*time.Second); err != nil {
		return false
	}
	if err := locker.Unlock(ctx, key, token); err != nil {
		return false
	}
	unlocked = true
	if _, err := b.Put(ctx, key, bytes.NewReader(val), int64(len(val)), nil); err != nil {
		return false
	}
	_ = b.Delete(ctx, key)
	return true
}

// probeReadWithRetry tolerates briefly eventually consistent reads.
func probeReadWithRetry(ctx context.Context, b Backend, key string) ([]byte, bool) {
	for attempt := 0; attempt < 6; attempt++ {
		rc, _, err := b.Get(ctx, key)
		if err == nil {
			data, rerr := io.ReadAll(rc)
			rc.Close()
			if rerr == nil {
				return data, true
			}
		} else if !errors.Is(err, ErrNotFound) {
			return nil, false
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil, false
}
