// Package instance manages local instance state, paths and the process lock.
package instance

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofrs/flock"
)

// ErrAlreadyRunning is returned when another process holds the data directory lock.
var ErrAlreadyRunning = errors.New("another GitOL instance is using this data directory")

// Paths describes local, disposable instance data paths.
type Paths struct {
	DataDir        string
	AuthFile       string
	InstanceIDFile string
	LockFile       string
	ProbeCacheFile string
	TLSDir         string
	CacheDir       string
	HooksDir       string
	TmpDir         string
	GitCacheDir    string
	MetaCacheDir   string
	QueueDir       string
	ReposDir       string
}

func NewPaths(dataDir string) Paths {
	clean := filepath.Clean(dataDir)
	cache := filepath.Join(clean, "cache")
	return Paths{
		DataDir:        clean,
		AuthFile:       filepath.Join(clean, "auth.json"),
		InstanceIDFile: filepath.Join(clean, "instance-id"),
		LockFile:       filepath.Join(clean, "instance.lock"),
		ProbeCacheFile: filepath.Join(clean, "probe-cache.json"),
		TLSDir:         filepath.Join(clean, "tls"),
		CacheDir:       cache,
		HooksDir:       filepath.Join(cache, "hooks"),
		TmpDir:         filepath.Join(cache, "tmp"),
		GitCacheDir:    filepath.Join(cache, "git"),
		MetaCacheDir:   filepath.Join(cache, "meta"),
		QueueDir:       filepath.Join(clean, "queue"),
		ReposDir:       filepath.Join(clean, "repos"),
	}
}

// EnsureDirs creates the instance data directories with private permissions.
func EnsureDirs(p Paths) error {
	for _, d := range []string{p.DataDir, p.TLSDir, p.CacheDir, p.HooksDir, p.TmpDir, p.GitCacheDir, p.MetaCacheDir, p.QueueDir, p.ReposDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("create %s: %w", d, err)
		}
	}
	return nil
}

// LoadOrCreateInstanceID returns a stable local instance ID (inst_<32 hex>).
func LoadOrCreateInstanceID(p Paths) (string, error) {
	if b, err := os.ReadFile(p.InstanceIDFile); err == nil {
		id := strings.TrimSpace(string(b))
		if strings.HasPrefix(id, "inst_") && len(id) > len("inst_") {
			return id, nil
		}
		if id != "" {
			return "", fmt.Errorf("invalid instance id file %s", p.InstanceIDFile)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	id := "inst_" + hex.EncodeToString(buf)
	if err := writeFileAtomic(p.InstanceIDFile, []byte(id+"\n"), 0o600); err != nil {
		return "", err
	}
	return id, nil
}

// Acquire takes an exclusive cross-process lock on the instance data directory.
func Acquire(p Paths) (func() error, error) {
	if err := os.MkdirAll(p.DataDir, 0o700); err != nil {
		return nil, err
	}
	fl := flock.New(p.LockFile)
	ok, err := fl.TryLock()
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", p.LockFile, err)
	}
	if !ok {
		return nil, ErrAlreadyRunning
	}
	_ = os.WriteFile(p.LockFile+".pid", []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600)
	return func() error {
		_ = os.Remove(p.LockFile + ".pid")
		return fl.Unlock()
	}, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gitol-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
