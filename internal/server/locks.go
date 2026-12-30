package server

import "sync"

// RepoLocks serializes operations on one repository within this instance.
type RepoLocks struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func NewRepoLocks() *RepoLocks {
	return &RepoLocks{locks: map[string]*sync.Mutex{}}
}

func lockKey(storageID, owner, name string) string {
	return storageID + "\x00" + owner + "\x00" + name
}

// Lock acquires the per-repo operation mutex and returns its unlock function.
func (l *RepoLocks) Lock(storageID, owner, name string) func() {
	key := lockKey(storageID, owner, name)
	l.mu.Lock()
	m, ok := l.locks[key]
	if !ok {
		m = &sync.Mutex{}
		l.locks[key] = m
	}
	l.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// TryLock acquires the per-repo mutex only if it is currently free.
func (l *RepoLocks) TryLock(storageID, owner, name string) (func(), bool) {
	key := lockKey(storageID, owner, name)
	l.mu.Lock()
	m, ok := l.locks[key]
	if !ok {
		m = &sync.Mutex{}
		l.locks[key] = m
	}
	l.mu.Unlock()
	if !m.TryLock() {
		return nil, false
	}
	return m.Unlock, true
}
