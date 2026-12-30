package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/BurntSushi/toml"
)

// Store performs atomic read-modify-write updates of the raw config file.
type Store struct {
	Path string
	mu   sync.Mutex
}

// SaveNew writes cfg to path, creating parent directories. Used by `gitol init`.
func SaveNew(path string, cfg *Config) error {
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := encodeTOML(cfg)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data, 0o600)
}

// Raw loads the raw config (defaults + file, no env overrides, raw placeholders kept).
func (s *Store) Raw() (*Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return loadRaw(s.Path)
}

// UpdateStorages mutates the raw storage list and writes the config atomically.
func (s *Store) UpdateStorages(mutate func([]StorageConfig) ([]StorageConfig, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := loadRaw(s.Path)
	if err != nil {
		return err
	}
	input := append([]StorageConfig(nil), cfg.Storages...)
	next, err := mutate(input)
	if err != nil {
		return err
	}
	cfg.Storages = next
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := encodeTOML(cfg)
	if err != nil {
		return err
	}
	return writeFileAtomic(s.Path, data, 0o600)
}

func encodeTOML(cfg *Config) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("# GitOL configuration. Values like ${ENV_VAR} are expanded at startup.\n")
	buf.WriteString("# Edits made through the WebUI/API rewrite this file without preserving comments.\n\n")
	enc := toml.NewEncoder(&buf)
	if err := enc.Encode(cfg); err != nil {
		return nil, fmt.Errorf("encode config: %w", err)
	}
	return buf.Bytes(), nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gitol-config-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
