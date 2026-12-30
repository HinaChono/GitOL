package auth

import (
	"sync"
	"time"
)

type rlEntry struct {
	failures    []time.Time
	lockedUntil time.Time
	nextLockout time.Duration
}

// RateLimiter tracks failures per key with exponential lockouts.
type RateLimiter struct {
	mu          sync.Mutex
	maxFailures int
	window      time.Duration
	baseLockout time.Duration
	maxLockout  time.Duration
	entries     map[string]*rlEntry
	now         func() time.Time
}

func NewRateLimiter(maxFailures int, window, baseLockout, maxLockout time.Duration, now func() time.Time) *RateLimiter {
	if now == nil {
		now = time.Now
	}
	if maxFailures <= 0 {
		maxFailures = 5
	}
	if window <= 0 {
		window = 10 * time.Minute
	}
	if baseLockout <= 0 {
		baseLockout = 30 * time.Second
	}
	if maxLockout <= 0 {
		maxLockout = 15 * time.Minute
	}
	return &RateLimiter{maxFailures: maxFailures, window: window, baseLockout: baseLockout, maxLockout: maxLockout, entries: map[string]*rlEntry{}, now: now}
}

func (l *RateLimiter) entryLocked(key string) *rlEntry {
	e, ok := l.entries[key]
	if !ok {
		e = &rlEntry{nextLockout: l.baseLockout}
		l.entries[key] = e
	}
	return e
}

// Allow reports whether key may attempt authentication now.
func (l *RateLimiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entryLocked(key)
	now := l.now()
	if now.Before(e.lockedUntil) {
		return false, e.lockedUntil.Sub(now)
	}
	return true, 0
}

// RecordFailure records a failed attempt and may set a lockout.
func (l *RateLimiter) RecordFailure(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entryLocked(key)
	now := l.now()
	cutoff := now.Add(-l.window)
	kept := e.failures[:0]
	for _, t := range e.failures {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	e.failures = append(kept, now)
	if len(e.failures) >= l.maxFailures {
		d := e.nextLockout
		if d <= 0 {
			d = l.baseLockout
		}
		e.lockedUntil = now.Add(d)
		next := d * 2
		if next > l.maxLockout {
			next = l.maxLockout
		}
		e.nextLockout = next
		e.failures = nil
	}
}

// RecordSuccess clears failure state for key.
func (l *RateLimiter) RecordSuccess(key string) {
	l.mu.Lock()
	delete(l.entries, key)
	l.mu.Unlock()
}
