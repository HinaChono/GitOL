package storage

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ProbeRecord is a persisted capability probe result for one storage connection.
type ProbeRecord struct {
	StorageID     string       `json:"storage_id"`
	Fingerprint   string       `json:"fingerprint"`
	ProbeVersion  int          `json:"probe_version"`
	Capabilities  Capabilities `json:"capabilities"`
	Tier          Tier         `json:"tier"`
	PreferredMode CoordMode    `json:"preferred_mode"`
	Warnings      []string     `json:"warnings,omitempty"`
	ProbedAt      time.Time    `json:"probed_at"`
	ExpiresAt     time.Time    `json:"expires_at"`
	LatencyMS     int64        `json:"latency_ms"`
}

// ProbeCacheTTL is how long a probe result stays verified before re-probing.
const ProbeCacheTTL = 24 * time.Hour

// ProbeCache stores probe records keyed by storage ID in probe-cache.json.
type ProbeCache struct {
	mu      sync.Mutex
	path    string
	records map[string]ProbeRecord
	now     func() time.Time
}

// NewProbeCache loads probe-cache.json. A missing or corrupt file yields an
// empty cache (all connections become unverified and are re-probed).
func NewProbeCache(path string, now func() time.Time) *ProbeCache {
	if now == nil {
		now = time.Now
	}
	c := &ProbeCache{path: path, records: map[string]ProbeRecord{}, now: now}
	b, err := os.ReadFile(path)
	if err == nil {
		var recs map[string]ProbeRecord
		if json.Unmarshal(b, &recs) == nil {
			for id, r := range recs {
				if r.StorageID == id {
					c.records[id] = r
				}
			}
		}
	}
	return c
}

// Get returns a verified record matching fingerprint/probeVersion and not expired.
func (c *ProbeCache) Get(id, fingerprint string) (ProbeRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.records[id]
	if !ok {
		return ProbeRecord{}, false
	}
	if r.Fingerprint != fingerprint || r.ProbeVersion != ProbeVersion {
		return ProbeRecord{}, false
	}
	now := c.now()
	if !r.ExpiresAt.IsZero() && !now.Before(r.ExpiresAt) {
		return ProbeRecord{}, false
	}
	return r, true
}

// Raw returns the stored record regardless of validity (for diagnostics).
func (c *ProbeCache) Raw(id string) (ProbeRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.records[id]
	return r, ok
}

// Put stores a record and saves the cache atomically.
func (c *ProbeCache) Put(r ProbeRecord) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records[r.StorageID] = r
	return c.saveLocked()
}

// Delete removes a record and saves.
func (c *ProbeCache) Delete(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.records, id)
	return c.saveLocked()
}

func (c *ProbeCache) List() []ProbeRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]ProbeRecord, 0, len(c.records))
	for _, r := range c.records {
		out = append(out, r)
	}
	return out
}

func (c *ProbeCache) saveLocked() error {
	if c.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(c.records, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gitol-probe-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, c.path); err != nil {
		return err
	}
	return nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
