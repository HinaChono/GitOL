package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// cacheMaintMinInterval throttles expensive cache-tree walks triggered by
	// read/push sync paths. Startup always performs one maintenance pass.
	cacheMaintMinInterval = 2 * time.Second
	tmpCleanupMaxAge      = 24 * time.Hour
	maxConcurrentStreams  = 8
)

// maintainCache enforces cache.max_bytes by evicting least-recently-used
// mirrors that are not in use by any in-process repository operation. The
// active mirror of the calling operation is skipped explicitly. All cached
// data is disposable: a later request rebuilds an evicted mirror on demand.
func (a *App) maintainCache(activeMirrorDir string) {
	if a.cache == nil {
		return
	}
	a.cacheMaintMu.Lock()
	now := a.now()
	if !a.lastCacheMaint.IsZero() && now.Sub(a.lastCacheMaint) < cacheMaintMinInterval {
		a.cacheMaintMu.Unlock()
		return
	}
	a.lastCacheMaint = now
	a.cacheMaintMu.Unlock()

	if a.cache.MaxBytes <= 0 {
		return
	}
	used := a.cache.UsedBytes()
	if used <= a.cache.MaxBytes {
		return
	}
	activeClean := ""
	if activeMirrorDir != "" {
		activeClean = filepath.Clean(activeMirrorDir)
	}
	for _, mu := range a.cache.MirrorUsages() {
		if used <= a.cache.MaxBytes {
			break
		}
		if activeClean != "" && filepath.Clean(mu.MirrorDir) == activeClean {
			continue
		}
		rel, err := filepath.Rel(a.cache.GitDir, mu.MirrorDir)
		if err != nil {
			continue
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) != 2 || !strings.HasSuffix(parts[1], ".git") {
			continue
		}
		storageID, repoName := parts[0], strings.TrimSuffix(parts[1], ".git")
		unlock, ok := a.locks.TryLock(storageID, "", repoName)
		if !ok {
			continue // mirror is in use by an in-process operation
		}
		rmErr := os.RemoveAll(mu.MirrorDir)
		if rmErr == nil {
			_ = os.Remove(mu.MetaPath)
		}
		unlock()
		if rmErr != nil {
			continue
		}
		used -= mu.Size
		a.log.Info("evicted cached mirror", "storage", storageID, "repo", repoName, "bytes", mu.Size)
	}
}

var errArchiveTooLarge = errors.New("archive exceeds max_archive_bytes")

// archiveLimitWriter caps the number of archive bytes streamed to a client.
// Headers are already sent when streaming starts, so exceeding the cap aborts
// git archive and leaves a truncated (invalid) archive rather than filling disk
// or the network indefinitely. The limit is enforced server-side and logged.
type archiveLimitWriter struct {
	w         io.Writer
	remaining int64
	exceeded  bool
}

func (l *archiveLimitWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if l.remaining <= 0 {
		l.exceeded = true
		return 0, errArchiveTooLarge
	}
	if int64(len(p)) > l.remaining {
		n, _ := l.w.Write(p[:l.remaining])
		l.remaining = 0
		l.exceeded = true
		if n < len(p) {
			return n, errArchiveTooLarge
		}
		return n, errArchiveTooLarge
	}
	n, err := l.w.Write(p)
	l.remaining -= int64(n)
	return n, err
}

// acquireStream bounds concurrent streaming raw/archive downloads. It waits for
// a slot or returns false when the client disconnects while waiting.
func (a *App) acquireStream(r *http.Request) (func(), bool) {
	select {
	case a.streamSem <- struct{}{}:
		return func() { <-a.streamSem }, true
	case <-r.Context().Done():
		return nil, false
	}
}
