// Package cache manages disposable local caches: git mirror repositories,
// sync markers, temporary files, hooks and LRU eviction.
package cache

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Layout describes the local cache directory layout.
type Layout struct {
	Root     string
	GitDir   string
	MetaDir  string
	CloudDir string
	TmpDir   string
	HooksDir string
	GitHome  string
	MaxBytes int64
}

// New creates a cache layout rooted at root.
func New(root string, maxBytes int64) *Layout {
	clean := filepath.Clean(root)
	return &Layout{
		Root:     clean,
		GitDir:   filepath.Join(clean, "git"),
		MetaDir:  filepath.Join(clean, "meta"),
		CloudDir: filepath.Join(clean, "cloud"),
		TmpDir:   filepath.Join(clean, "tmp"),
		HooksDir: filepath.Join(clean, "hooks"),
		GitHome:  filepath.Join(clean, "git-home"),
		MaxBytes: maxBytes,
	}
}

// EnsureDirs creates all cache directories with private permissions.
func (l *Layout) EnsureDirs() error {
	for _, d := range []string{l.Root, l.GitDir, l.MetaDir, l.CloudDir, l.TmpDir, l.HooksDir, l.GitHome} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("create cache dir %s: %w", d, err)
		}
	}
	return nil
}

// MirrorDir returns the bare mirror path for a repository copy on one storage.
func (l *Layout) MirrorDir(storageID, name string) string {
	return filepath.Join(l.GitDir, storageID, name+".git")
}

// MetaFile returns the sync marker path for a repository mirror.
func (l *Layout) MetaFile(storageID, name string) string {
	return filepath.Join(l.MetaDir, storageID, name+".json")
}

// CloudCacheDir returns the immutable cloud metadata cache directory for a repository.
func (l *Layout) CloudCacheDir(storageID, name string) string {
	return filepath.Join(l.CloudDir, storageID, name)
}

// MirrorMeta is the local marker recording the last successfully synced cloud state.
type MirrorMeta struct {
	Generation   int     `json:"generation"`
	Snapshot     *string `json:"snapshot"`
	HeadSymbolic string  `json:"head_symbolic"`
	RefsHash     string  `json:"refs_hash"`
}

// ReadMirrorMeta loads a marker. ok is false when missing or invalid.
func ReadMirrorMeta(path string) (MirrorMeta, bool) {
	var m MirrorMeta
	b, err := os.ReadFile(path)
	if err != nil {
		return m, false
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, false
	}
	if m.HeadSymbolic == "" || m.RefsHash == "" || m.Generation < 0 {
		return m, false
	}
	return m, true
}

// WriteMirrorMeta atomically writes a marker, also touching its mtime for LRU.
func WriteMirrorMeta(path string, m MirrorMeta) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".meta-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// TouchMeta updates a marker's mtime to now for LRU ordering.
func TouchMeta(path string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	_ = os.Chtimes(path, now, now)
}

// RemoveMirror deletes a mirror directory and its marker.
func (l *Layout) RemoveMirror(storageID, name string) error {
	if err := os.RemoveAll(l.MirrorDir(storageID, name)); err != nil {
		return err
	}
	_ = os.Remove(l.MetaFile(storageID, name))
	return nil
}

// Rebuild removes all mirrors and markers (auth/config are elsewhere).
func (l *Layout) Rebuild() error {
	for _, d := range []string{l.GitDir, l.MetaDir} {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// CleanTmp removes temporary entries older than maxAge.
func (l *Layout) CleanTmp(maxAge time.Duration, now time.Time) error {
	entries, err := os.ReadDir(l.TmpDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > maxAge {
			_ = os.RemoveAll(filepath.Join(l.TmpDir, e.Name()))
		}
	}
	return nil
}

// DirSize returns the total size of regular files under dir.
func DirSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			if info, ierr := d.Info(); ierr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// UsedBytes returns bytes currently used by cached mirrors.
func (l *Layout) UsedBytes() int64 { return DirSize(l.GitDir) }

// MirrorUsage describes one cached mirror for LRU bookkeeping.
type MirrorUsage struct {
	MirrorDir string
	MetaPath  string
	ModTime   time.Time
	Size      int64
}

// MirrorUsages returns cached mirrors ordered least-recently-used first.
// Markers without a valid mirror entry are included with Size 0 so callers can
// clean them up. Errors while walking are ignored; a missing meta dir yields nil.
func (l *Layout) MirrorUsages() []MirrorUsage {
	var out []MirrorUsage
	_ = filepath.WalkDir(l.MetaDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".json") {
			return nil
		}
		rel, rerr := filepath.Rel(l.MetaDir, p)
		if rerr != nil {
			return nil
		}
		name := strings.TrimSuffix(filepath.Base(rel), ".json")
		sub := filepath.Dir(rel)
		mirror := filepath.Join(l.GitDir, sub, name+".git")
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		out = append(out, MirrorUsage{MirrorDir: mirror, MetaPath: p, ModTime: info.ModTime(), Size: DirSize(mirror)})
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].MirrorDir < out[j].MirrorDir
		}
		return out[i].ModTime.Before(out[j].ModTime)
	})
	return out
}

// EvictLRU removes least-recently-used mirrors (and their markers) until
// used + needBytes <= MaxBytes. excludeMirrorDir (if non-empty) is never evicted.
// If MaxBytes <= 0, nothing is evicted.
func (l *Layout) EvictLRU(excludeMirrorDir string, needBytes int64) ([]string, error) {
	if l.MaxBytes <= 0 {
		return nil, nil
	}
	used := l.UsedBytes()
	if used+needBytes <= l.MaxBytes {
		return nil, nil
	}
	var removed []string
	for _, c := range l.MirrorUsages() {
		if used+needBytes <= l.MaxBytes {
			break
		}
		if excludeMirrorDir != "" && filepath.Clean(c.MirrorDir) == filepath.Clean(excludeMirrorDir) {
			continue
		}
		if err := os.RemoveAll(c.MirrorDir); err != nil {
			continue
		}
		_ = os.Remove(c.MetaPath)
		used -= c.Size
		removed = append(removed, c.MirrorDir)
	}
	return removed, nil
}
