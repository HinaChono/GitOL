package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/core/format"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/storage/s3"
	"github.com/HinaChono/GitOL/internal/core/storage/webdav"
)

var (
	ErrStorageNotFound           = errors.New("storage connection not found")
	ErrStorageConfigInvalid      = errors.New("invalid storage configuration")
	ErrStorageNotWritable        = errors.New("storage is not writable")
	ErrStorageUnavailable        = errors.New("storage is unavailable")
	ErrStorageUnauthorized       = errors.New("storage authentication failed")
	ErrStorageIncomplete         = errors.New("storage root is incomplete")
	ErrStorageInvalid            = errors.New("storage manifest is invalid")
	ErrStorageFormatUnsupported  = errors.New("unsupported storage format version")
	ErrStorageAlreadyInitialized = errors.New("storage root is already initialized")
	ErrStorageDuplicateRoot      = errors.New("storage root is already connected by another storage connection")
	ErrStorageHasRepos           = errors.New("storage connection still has repositories")
	ErrStorageIDExists           = errors.New("storage connection id already exists")
)

const (
	manifestKey      = ".gitol/manifest.json"
	manifestPollMax  = 900 * time.Millisecond
	manifestPollStep = 40 * time.Millisecond
)

// StorageInput is the API input for creating/testing a storage connection.
type StorageInput struct {
	ID           string `json:"id"`
	Type         string `json:"type"`
	Description  string `json:"description,omitempty"`
	Coordination string `json:"coordination,omitempty"`
	Mode         string `json:"mode,omitempty"` // attach | initialize

	Endpoint     string `json:"endpoint,omitempty"`
	Region       string `json:"region,omitempty"`
	Bucket       string `json:"bucket,omitempty"`
	Prefix       string `json:"prefix,omitempty"`
	PathStyle    *bool  `json:"path_style,omitempty"`
	AccessKey    string `json:"access_key,omitempty"`
	SecretKey    string `json:"secret_key,omitempty"`
	SessionToken string `json:"session_token,omitempty"`

	URL      string `json:"url,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	CACert   string `json:"ca_cert,omitempty"`
}

func (in StorageInput) toConfig() config.StorageConfig {
	sc := config.StorageConfig{
		ID: in.ID, Type: in.Type, Description: in.Description, Coordination: in.Coordination,
		Endpoint: in.Endpoint, Region: in.Region, Bucket: in.Bucket, Prefix: in.Prefix, PathStyle: in.PathStyle,
		AccessKey: in.AccessKey, SecretKey: in.SecretKey, SessionToken: in.SessionToken,
		URL: in.URL, Username: in.Username, Password: in.Password, CACert: in.CACert,
	}
	sc.Normalize()
	return sc
}

// StoragePatch updates an existing connection; nil fields keep the old value.
// Empty secret values also keep the old secret (write-only rotation).
type StoragePatch struct {
	Description  *string `json:"description,omitempty"`
	Coordination *string `json:"coordination,omitempty"`
	Endpoint     *string `json:"endpoint,omitempty"`
	Region       *string `json:"region,omitempty"`
	Bucket       *string `json:"bucket,omitempty"`
	Prefix       *string `json:"prefix,omitempty"`
	PathStyle    *bool   `json:"path_style,omitempty"`
	AccessKey    *string `json:"access_key,omitempty"`
	SecretKey    *string `json:"secret_key,omitempty"`
	SessionToken *string `json:"session_token,omitempty"`
	URL          *string `json:"url,omitempty"`
	Username     *string `json:"username,omitempty"`
	Password     *string `json:"password,omitempty"`
	CACert       *string `json:"ca_cert,omitempty"`
}

func (p StoragePatch) apply(sc *config.StorageConfig) {
	if p.Description != nil {
		sc.Description = *p.Description
	}
	if p.Coordination != nil {
		sc.Coordination = *p.Coordination
	}
	if p.Endpoint != nil {
		sc.Endpoint = *p.Endpoint
	}
	if p.Region != nil {
		sc.Region = *p.Region
	}
	if p.Bucket != nil {
		sc.Bucket = *p.Bucket
	}
	if p.Prefix != nil {
		sc.Prefix = *p.Prefix
	}
	if p.PathStyle != nil {
		sc.PathStyle = p.PathStyle
	}
	if p.AccessKey != nil && *p.AccessKey != "" {
		sc.AccessKey = *p.AccessKey
	}
	if p.SecretKey != nil && *p.SecretKey != "" {
		sc.SecretKey = *p.SecretKey
	}
	if p.SessionToken != nil {
		sc.SessionToken = *p.SessionToken
	}
	if p.URL != nil {
		sc.URL = *p.URL
	}
	if p.Username != nil {
		sc.Username = *p.Username
	}
	if p.Password != nil && *p.Password != "" {
		sc.Password = *p.Password
	}
	if p.CACert != nil {
		sc.CACert = *p.CACert
	}
}

// ProbeView is the API representation of capability probe status.
type ProbeView struct {
	State        string                `json:"state"` // verified | unverified | unreachable
	Tier         string                `json:"tier,omitempty"`
	Mode         string                `json:"mode,omitempty"`
	Capabilities *storage.Capabilities `json:"capabilities,omitempty"`
	Warnings     []string              `json:"warnings,omitempty"`
	ProbedAt     *time.Time            `json:"probed_at,omitempty"`
	ExpiresAt    *time.Time            `json:"expires_at,omitempty"`
	Error        string                `json:"error,omitempty"`
}

// StorageView is the masked API view of a storage connection.
type StorageView struct {
	ID           string         `json:"id"`
	Type         string         `json:"type"`
	Description  string         `json:"description,omitempty"`
	Coordination string         `json:"coordination"`
	Config       map[string]any `json:"config"`
	Probe        ProbeView      `json:"probe"`
	RepoCount    int            `json:"repo_count"`
}

type storageEntry struct {
	id          string
	raw         config.StorageConfig
	resolved    config.ResolvedStorage
	backend     storage.Backend
	fingerprint string

	probeMu sync.Mutex

	mu        sync.Mutex
	lastError string
}

// entrySnapshot is a consistent copy of the mutable fields of a storageEntry.
type entrySnapshot struct {
	id          string
	raw         config.StorageConfig
	resolved    config.ResolvedStorage
	backend     storage.Backend
	fingerprint string
	lastError   string
}

func (e *storageEntry) snapshot() entrySnapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	return entrySnapshot{
		id: e.id, raw: e.raw, resolved: e.resolved, backend: e.backend,
		fingerprint: e.fingerprint, lastError: e.lastError,
	}
}

// StorageManager owns configured storage connections, capability probing and
// the write gate.
type StorageManager struct {
	adminMu        sync.Mutex // serializes Add/Update so root-duplicate checks are atomic
	mu             sync.RWMutex
	entries        map[string]*storageEntry
	cache          *storage.ProbeCache
	cfgStore       *config.Store
	defaultOwner   string
	now            func() time.Time
	probeTimeout   time.Duration
	backendFactory func(ctx context.Context, rs config.ResolvedStorage) (storage.Backend, error)
}

type StorageManagerOptions struct {
	DefaultOwner string
	Now          func() time.Time
	ProbeTimeout time.Duration
	// BackendFactory overrides backend construction (used by tests/fault injection).
	BackendFactory func(ctx context.Context, rs config.ResolvedStorage) (storage.Backend, error)
}

func NewStorageManager(cfg *config.Config, cfgStore *config.Store, probeCachePath string, opts StorageManagerOptions) (*StorageManager, error) {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	timeout := opts.ProbeTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	factory := opts.BackendFactory
	if factory == nil {
		factory = buildBackend
	}
	sm := &StorageManager{
		entries: map[string]*storageEntry{}, cache: storage.NewProbeCache(probeCachePath, now),
		cfgStore: cfgStore, defaultOwner: opts.DefaultOwner, now: now, probeTimeout: timeout,
		backendFactory: factory,
	}
	if sm.defaultOwner == "" {
		sm.defaultOwner = config.DefaultOwner
	}
	resolved, err := cfg.ResolveStorages()
	if err != nil {
		return nil, err
	}
	for i, rs := range resolved {
		raw := cfg.Storages[i]
		b, err := sm.backendFactory(context.Background(), rs)
		if err != nil {
			return nil, fmt.Errorf("storage %s: %w", rs.ID, err)
		}
		fp, err := rs.Fingerprint()
		if err != nil {
			return nil, err
		}
		sm.entries[rs.ID] = &storageEntry{id: rs.ID, raw: raw, resolved: rs, backend: b, fingerprint: fp}
	}
	return sm, nil
}

func buildBackend(ctx context.Context, rs config.ResolvedStorage) (storage.Backend, error) {
	switch rs.Type {
	case "s3":
		b, err := s3.New(ctx, s3.Config{
			Endpoint: rs.Endpoint, Region: rs.Region, Bucket: rs.Bucket, Prefix: rs.Prefix,
			AccessKey: rs.AccessKey, SecretKey: rs.SecretKey, SessionToken: rs.SessionToken, PathStyle: rs.PathStyle,
		})
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrStorageConfigInvalid, err)
		}
		return b, nil
	case "webdav":
		b, err := webdav.New(webdav.Config{URL: rs.URL, Username: rs.Username, Password: rs.Password, CACert: rs.CACert})
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrStorageConfigInvalid, err)
		}
		return b, nil
	default:
		return nil, fmt.Errorf("%w: unsupported storage type %q", ErrStorageConfigInvalid, rs.Type)
	}
}

// ReadManifest reads and validates .gitol/manifest.json.
func ReadManifest(ctx context.Context, b storage.Backend) (*format.Manifest, error) {
	rc, _, err := b.Get(ctx, manifestKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, ErrStorageIncomplete
		}
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 1<<20+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 1<<20 {
		return nil, fmt.Errorf("%w: manifest too large", ErrStorageInvalid)
	}
	var m format.Manifest
	if err := format.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStorageInvalid, err)
	}
	if m.FormatVersion != format.FormatVersion {
		return nil, fmt.Errorf("%w: format_version %d", ErrStorageFormatUnsupported, m.FormatVersion)
	}
	if err := format.ValidateManifest(&m); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStorageInvalid, err)
	}
	return &m, nil
}

func manifestClassification(err error) error {
	switch {
	case errors.Is(err, ErrStorageIncomplete), errors.Is(err, ErrStorageInvalid), errors.Is(err, ErrStorageFormatUnsupported), errors.Is(err, ErrStorageAlreadyInitialized):
		return err
	case errors.Is(err, storage.ErrUnauthorized):
		return fmt.Errorf("%w: %v", ErrStorageUnauthorized, err)
	case errors.Is(err, storage.ErrNotFound):
		return ErrStorageIncomplete
	default:
		return err
	}
}

// InitManifest performs the exclusive manifest declaration for initialize mode.
func InitManifest(ctx context.Context, b storage.Backend, claimMode storage.CoordMode, now time.Time) (*format.Manifest, error) {
	m := format.NewManifest(now)
	data, err := format.Marshal(m)
	if err != nil {
		return nil, err
	}
	putPlain := func() (*format.Manifest, error) {
		if _, err := b.Put(ctx, manifestKey, bytes.NewReader(data), int64(len(data)), nil); err != nil {
			return nil, manifestClassification(err)
		}
		return &m, nil
	}
	classifyAfterClaim := func() (*format.Manifest, error) {
		deadline := time.Now().Add(manifestPollMax)
		for {
			_, rerr := ReadManifest(ctx, b)
			switch {
			case rerr == nil:
				return nil, ErrStorageAlreadyInitialized
			case errors.Is(rerr, ErrStorageInvalid), errors.Is(rerr, ErrStorageFormatUnsupported):
				return nil, rerr
			case errors.Is(rerr, ErrStorageIncomplete):
				if !time.Now().Before(deadline) {
					return nil, ErrStorageIncomplete
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(manifestPollStep):
				}
			default:
				return nil, manifestClassification(rerr)
			}
		}
	}
	switch claimMode {
	case storage.ModeCAS:
		if _, err := b.Put(ctx, manifestKey, bytes.NewReader(data), int64(len(data)), &storage.Precondition{IfNoneMatch: "*"}); err == nil {
			return &m, nil
		} else if errors.Is(err, storage.ErrPreconditionFailed) {
			_, rerr := ReadManifest(ctx, b)
			switch {
			case rerr == nil:
				return nil, ErrStorageAlreadyInitialized
			case errors.Is(rerr, ErrStorageInvalid), errors.Is(rerr, ErrStorageFormatUnsupported), errors.Is(rerr, ErrStorageIncomplete):
				return nil, rerr
			default:
				return nil, manifestClassification(rerr)
			}
		} else {
			return nil, manifestClassification(err)
		}
	case storage.ModeServerLock, storage.ModeSingleWriter:
		err := b.MkdirExclusive(ctx, ".gitol")
		switch {
		case err == nil:
			return putPlain()
		case errors.Is(err, storage.ErrAlreadyExists):
			return classifyAfterClaim()
		case errors.Is(err, storage.ErrUnsupported):
			// No directory primitive; check for an existing manifest first.
			_, rerr := ReadManifest(ctx, b)
			if rerr == nil {
				return nil, ErrStorageAlreadyInitialized
			}
			if errors.Is(rerr, ErrStorageInvalid) || errors.Is(rerr, ErrStorageFormatUnsupported) {
				return nil, rerr
			}
			if errors.Is(rerr, ErrStorageIncomplete) {
				// No manifest: refuse to write into an existing .gitol prefix with
				// residue (objects without manifest). An untouched prefix is safe.
				residue, lerr := storage.ListAll(ctx, b, ".gitol/")
				if lerr != nil {
					return nil, manifestClassification(lerr)
				}
				if len(residue) > 0 {
					return nil, ErrStorageIncomplete
				}
				return putPlain()
			}
			return nil, manifestClassification(rerr)
		default:
			return nil, manifestClassification(err)
		}
	default:
		return nil, fmt.Errorf("%w: unsupported coordination mode %q", ErrStorageConfigInvalid, claimMode)
	}
}

func attachOrInit(ctx context.Context, b storage.Backend, mode string, claimMode storage.CoordMode, now time.Time) (*format.Manifest, error) {
	switch mode {
	case "attach":
		m, err := ReadManifest(ctx, b)
		if err != nil {
			return nil, manifestClassification(err)
		}
		return m, nil
	case "initialize":
		return InitManifest(ctx, b, claimMode, now)
	default:
		return nil, fmt.Errorf("%w: mode must be attach or initialize", ErrStorageConfigInvalid)
	}
}

// checkDuplicateRoot rejects a candidate connection when another configured
// connection (different ID) already points at the same canonical storage root.
// Callers hold adminMu.
func (s *StorageManager) checkDuplicateRoot(currentID string, candidate config.ResolvedStorage) error {
	ident := config.StorageRootIdentity(candidate)
	s.mu.RLock()
	entries := make([]*storageEntry, 0, len(s.entries))
	for _, e := range s.entries {
		entries = append(entries, e)
	}
	s.mu.RUnlock()
	for _, e := range entries {
		snap := e.snapshot()
		if snap.id == currentID {
			continue
		}
		if config.StorageRootIdentity(snap.resolved) == ident {
			return fmt.Errorf("%w: conflicts with storage %q", ErrStorageDuplicateRoot, snap.id)
		}
	}
	return nil
}

func (s *StorageManager) entry(id string) (*storageEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[id]
	if !ok {
		return nil, ErrStorageNotFound
	}
	return e, nil
}

// Backend returns the storage backend for a configured connection.
func (s *StorageManager) Backend(id string) (storage.Backend, error) {
	e, err := s.entry(id)
	if err != nil {
		return nil, err
	}
	return e.snapshot().backend, nil
}

func (s *StorageManager) mapProbeErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, storage.ErrUnauthorized) {
		return fmt.Errorf("%w: %v", ErrStorageUnauthorized, err)
	}
	if errors.Is(err, ErrStorageUnauthorized) || errors.Is(err, ErrStorageUnavailable) {
		return err
	}
	return fmt.Errorf("%w: %v", ErrStorageUnavailable, err)
}

func (s *StorageManager) probeBackend(ctx context.Context, b storage.Backend) (storage.ProbeResult, error) {
	pctx, cancel := context.WithTimeout(ctx, s.probeTimeout)
	defer cancel()
	start := time.Now()
	res, err := storage.Probe(pctx, b, storage.ProbeOptions{})
	if err != nil {
		return storage.ProbeResult{}, err
	}
	_ = start
	return res, nil
}

// probeEntryLocked probes e; caller must hold e.probeMu. It updates the persisted cache.
func (s *StorageManager) probeEntryLocked(ctx context.Context, e *storageEntry) (storage.ProbeRecord, error) {
	pctx, cancel := context.WithTimeout(ctx, s.probeTimeout)
	defer cancel()
	start := time.Now()
	snap := e.snapshot()
	res, err := storage.Probe(pctx, snap.backend, storage.ProbeOptions{})
	if err != nil {
		e.mu.Lock()
		e.lastError = err.Error()
		e.mu.Unlock()
		return storage.ProbeRecord{}, err
	}
	// A configured connection must also carry a readable, compatible flat manifest.
	if _, merr := ReadManifest(pctx, snap.backend); merr != nil {
		merr = manifestClassification(merr)
		e.mu.Lock()
		e.lastError = merr.Error()
		e.mu.Unlock()
		return storage.ProbeRecord{}, merr
	}
	now := s.now()
	rec := storage.ProbeRecord{
		StorageID: snap.id, Fingerprint: snap.fingerprint, ProbeVersion: storage.ProbeVersion,
		Capabilities: res.Capabilities, Tier: res.Tier, PreferredMode: res.PreferredMode, Warnings: res.Warnings,
		ProbedAt: now, ExpiresAt: now.Add(storage.ProbeCacheTTL), LatencyMS: time.Since(start).Milliseconds(),
	}
	_ = s.cache.Put(rec)
	e.mu.Lock()
	e.lastError = ""
	e.mu.Unlock()
	return rec, nil
}

func (s *StorageManager) allowedMode(coordination string, rec storage.ProbeRecord) (storage.CoordMode, error) {
	if coordination == "single-writer" {
		return storage.ModeSingleWriter, nil
	}
	if rec.Tier == storage.TierFull {
		return rec.PreferredMode, nil
	}
	return "", fmt.Errorf("%w: storage capabilities are limited; configure coordination=\"single-writer\" explicitly if only one instance writes", ErrStorageNotWritable)
}

// EnsureWritable implements storage.Gate: verifies capabilities (TTL/fingerprint)
// via a synchronous probe when needed, then returns the coordination mode.
func (s *StorageManager) EnsureWritable(ctx context.Context, storageID string) (storage.CoordMode, error) {
	e, err := s.entry(storageID)
	if err != nil {
		return "", err
	}
	snap := e.snapshot()
	if rec, ok := s.cache.Get(snap.id, snap.fingerprint); ok {
		return s.allowedMode(snap.raw.Coordination, rec)
	}
	e.probeMu.Lock()
	defer e.probeMu.Unlock()
	snap = e.snapshot()
	if rec, ok := s.cache.Get(snap.id, snap.fingerprint); ok {
		return s.allowedMode(snap.raw.Coordination, rec)
	}
	rec, err := s.probeEntryLocked(ctx, e)
	if err != nil {
		return "", s.mapProbeErr(err)
	}
	return s.allowedMode(snap.raw.Coordination, rec)
}

// ProbeSaved synchronously re-probes an existing connection, refreshing the cache on success.
func (s *StorageManager) ProbeSaved(ctx context.Context, id string) (storage.ProbeResult, error) {
	e, err := s.entry(id)
	if err != nil {
		return storage.ProbeResult{}, err
	}
	e.probeMu.Lock()
	defer e.probeMu.Unlock()
	rec, err := s.probeEntryLocked(ctx, e)
	if err != nil {
		return storage.ProbeResult{}, s.mapProbeErr(err)
	}
	return storage.ProbeResult{Capabilities: rec.Capabilities, Tier: rec.Tier, PreferredMode: rec.PreferredMode, Warnings: rec.Warnings}, nil
}

// ProbeCandidate synchronously probes an unsaved candidate configuration.
func (s *StorageManager) ProbeCandidate(ctx context.Context, in StorageInput) (storage.ProbeResult, error) {
	raw := in.toConfig()
	resolved, err := raw.Resolve()
	if err != nil {
		return storage.ProbeResult{}, fmt.Errorf("%w: %v", ErrStorageConfigInvalid, err)
	}
	b, err := s.backendFactory(ctx, resolved)
	if err != nil {
		return storage.ProbeResult{}, err
	}
	res, err := s.probeBackend(ctx, b)
	if err != nil {
		return storage.ProbeResult{}, s.mapProbeErr(err)
	}
	return res, nil
}

func maskedConfig(raw config.StorageConfig, resolved config.ResolvedStorage) map[string]any {
	out := map[string]any{
		"description":  raw.Description,
		"coordination": raw.Coordination,
	}
	switch raw.Type {
	case "s3":
		out["endpoint"] = raw.Endpoint
		out["region"] = raw.Region
		out["bucket"] = raw.Bucket
		out["prefix"] = raw.Prefix
		out["path_style"] = resolved.PathStyle
		out["has_access_key"] = resolved.AccessKey != ""
		out["has_secret_key"] = resolved.SecretKey != ""
		out["has_session_token"] = resolved.SessionToken != ""
	case "webdav":
		out["url"] = raw.URL
		out["username"] = raw.Username
		out["ca_cert"] = raw.CACert
		out["has_password"] = resolved.Password != ""
	}
	return out
}

func (s *StorageManager) viewForEntry(e *storageEntry) StorageView {
	snap := e.snapshot()
	lastErr := snap.lastError
	v := StorageView{
		ID: snap.id, Type: snap.resolved.Type, Description: snap.raw.Description,
		Coordination: snap.raw.Coordination,
		Config:       maskedConfig(snap.raw, snap.resolved),
		Probe:        ProbeView{State: "unverified"},
	}
	if rec, ok := s.cache.Get(snap.id, snap.fingerprint); ok {
		tier := string(rec.Tier)
		mode := string(rec.PreferredMode)
		if snap.raw.Coordination == "single-writer" {
			mode = string(storage.ModeSingleWriter)
		}
		pa, ea := rec.ProbedAt, rec.ExpiresAt
		caps := rec.Capabilities
		v.Probe = ProbeView{State: "verified", Tier: tier, Mode: mode, Capabilities: &caps, Warnings: rec.Warnings, ProbedAt: &pa, ExpiresAt: &ea}
	} else if rawRec, ok := s.cache.Raw(snap.id); ok && rawRec.Fingerprint == snap.fingerprint {
		pa, ea := rawRec.ProbedAt, rawRec.ExpiresAt
		w := rawRec.Warnings
		v.Probe = ProbeView{State: "unverified", Tier: string(rawRec.Tier), Mode: string(rawRec.PreferredMode), Warnings: w, ProbedAt: &pa, ExpiresAt: &ea}
	}
	if lastErr != "" {
		v.Probe.Error = lastErr
		if v.Probe.State != "verified" {
			v.Probe.State = "unreachable"
		}
	}
	return v
}

// ListViews returns masked storage views sorted by ID.
func (s *StorageManager) ListViews(ctx context.Context) []StorageView {
	s.mu.RLock()
	entries := make([]*storageEntry, 0, len(s.entries))
	for _, e := range s.entries {
		entries = append(entries, e)
	}
	s.mu.RUnlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].id < entries[j].id })
	out := make([]StorageView, 0, len(entries))
	for _, e := range entries {
		out = append(out, s.viewForEntry(e))
	}
	return out
}

// View returns one masked storage view.
func (s *StorageManager) View(ctx context.Context, id string) (StorageView, error) {
	e, err := s.entry(id)
	if err != nil {
		return StorageView{}, err
	}
	return s.viewForEntry(e), nil
}

// Add creates a new storage connection: probe candidate -> attach/init manifest -> save config -> register.
func (s *StorageManager) Add(ctx context.Context, in StorageInput) (StorageView, error) {
	s.adminMu.Lock()
	defer s.adminMu.Unlock()
	raw := in.toConfig()
	resolved, err := raw.Resolve()
	if err != nil {
		return StorageView{}, fmt.Errorf("%w: %v", ErrStorageConfigInvalid, err)
	}
	if err := s.checkDuplicateRoot(raw.ID, resolved); err != nil {
		return StorageView{}, err
	}
	if raw.Coordination != "auto" && raw.Coordination != "single-writer" {
		return StorageView{}, fmt.Errorf("%w: coordination must be auto or single-writer", ErrStorageConfigInvalid)
	}
	if in.Mode != "attach" && in.Mode != "initialize" {
		return StorageView{}, fmt.Errorf("%w: mode must be attach or initialize", ErrStorageConfigInvalid)
	}
	s.mu.RLock()
	_, exists := s.entries[raw.ID]
	s.mu.RUnlock()
	if exists {
		return StorageView{}, ErrStorageIDExists
	}
	// Also check raw config for an id that failed startup earlier.
	if rawCfg, err := s.cfgStore.Raw(); err == nil {
		for _, sc := range rawCfg.Storages {
			if sc.ID == raw.ID {
				return StorageView{}, ErrStorageIDExists
			}
		}
	}
	b, err := s.backendFactory(ctx, resolved)
	if err != nil {
		return StorageView{}, err
	}
	res, err := s.probeBackend(ctx, b)
	if err != nil {
		return StorageView{}, s.mapProbeErr(err)
	}
	if raw.Coordination != "single-writer" && res.Tier != storage.TierFull {
		return StorageView{}, fmt.Errorf("%w: probed capabilities are limited; set coordination=\"single-writer\" explicitly to allow single-writer mode", ErrStorageNotWritable)
	}
	claimMode := storage.ModeSingleWriter
	if raw.Coordination != "single-writer" {
		claimMode = res.PreferredMode
	}
	if _, err := attachOrInit(ctx, b, in.Mode, claimMode, s.now()); err != nil {
		return StorageView{}, err
	}
	fp, err := resolved.Fingerprint()
	if err != nil {
		return StorageView{}, err
	}
	if err := s.cfgStore.UpdateStorages(func(list []config.StorageConfig) ([]config.StorageConfig, error) {
		for _, sc := range list {
			if sc.ID == raw.ID {
				return nil, ErrStorageIDExists
			}
		}
		return append(list, raw), nil
	}); err != nil {
		if errors.Is(err, ErrStorageIDExists) {
			return StorageView{}, err
		}
		return StorageView{}, fmt.Errorf("%w: save config: %v", ErrStorageConfigInvalid, err)
	}
	now := s.now()
	rec := storage.ProbeRecord{
		StorageID: raw.ID, Fingerprint: fp, ProbeVersion: storage.ProbeVersion,
		Capabilities: res.Capabilities, Tier: res.Tier, PreferredMode: res.PreferredMode, Warnings: res.Warnings,
		ProbedAt: now, ExpiresAt: now.Add(storage.ProbeCacheTTL),
	}
	_ = s.cache.Put(rec)
	e := &storageEntry{id: raw.ID, raw: raw, resolved: resolved, backend: b, fingerprint: fp}
	s.mu.Lock()
	s.entries[raw.ID] = e
	s.mu.Unlock()
	return s.viewForEntry(e), nil
}

// Update modifies an existing storage connection with a candidate probe before saving.
func (s *StorageManager) Update(ctx context.Context, id string, patch StoragePatch) (StorageView, error) {
	s.adminMu.Lock()
	defer s.adminMu.Unlock()
	e, err := s.entry(id)
	if err != nil {
		return StorageView{}, err
	}
	e.probeMu.Lock()
	defer e.probeMu.Unlock()
	rawCfg, err := s.cfgStore.Raw()
	if err != nil {
		return StorageView{}, err
	}
	idx := -1
	var candidate config.StorageConfig
	for i, sc := range rawCfg.Storages {
		if sc.ID == id {
			idx = i
			candidate = sc
			break
		}
	}
	if idx < 0 {
		return StorageView{}, ErrStorageNotFound
	}
	patch.apply(&candidate)
	candidate.Normalize()
	resolved, err := candidate.Resolve()
	if err != nil {
		return StorageView{}, fmt.Errorf("%w: %v", ErrStorageConfigInvalid, err)
	}
	if err := s.checkDuplicateRoot(id, resolved); err != nil {
		return StorageView{}, err
	}
	b, err := s.backendFactory(ctx, resolved)
	if err != nil {
		return StorageView{}, err
	}
	res, err := s.probeBackend(ctx, b)
	if err != nil {
		return StorageView{}, s.mapProbeErr(err)
	}
	if candidate.Coordination != "single-writer" && res.Tier != storage.TierFull {
		return StorageView{}, fmt.Errorf("%w: probed capabilities are limited; set coordination=\"single-writer\" explicitly", ErrStorageNotWritable)
	}
	if _, err := ReadManifest(ctx, b); err != nil {
		return StorageView{}, manifestClassification(err)
	}
	fp, err := resolved.Fingerprint()
	if err != nil {
		return StorageView{}, err
	}
	if err := s.cfgStore.UpdateStorages(func(list []config.StorageConfig) ([]config.StorageConfig, error) {
		for i := range list {
			if list[i].ID == id {
				list[i] = candidate
				return list, nil
			}
		}
		return nil, ErrStorageNotFound
	}); err != nil {
		return StorageView{}, fmt.Errorf("%w: save config: %v", ErrStorageConfigInvalid, err)
	}
	now := s.now()
	rec := storage.ProbeRecord{
		StorageID: id, Fingerprint: fp, ProbeVersion: storage.ProbeVersion,
		Capabilities: res.Capabilities, Tier: res.Tier, PreferredMode: res.PreferredMode, Warnings: res.Warnings,
		ProbedAt: now, ExpiresAt: now.Add(storage.ProbeCacheTTL),
	}
	_ = s.cache.Put(rec)
	e.mu.Lock()
	e.raw = candidate
	e.resolved = resolved
	e.backend = b
	e.fingerprint = fp
	e.lastError = ""
	e.mu.Unlock()
	return s.viewForEntry(e), nil
}

// Delete removes a storage connection from local config/cache (never cloud data).
// It refuses when any repository objects exist under repos/.
func (s *StorageManager) Delete(ctx context.Context, id string) error {
	e, err := s.entry(id)
	if err != nil {
		return err
	}
	e.probeMu.Lock()
	defer e.probeMu.Unlock()
	snap := e.snapshot()
	repoCount := 0
	if objs, lerr := storage.ListAll(ctx, snap.backend, "repos/"); lerr != nil {
		return s.mapProbeErr(lerr)
	} else {
		repoCount = len(objs)
	}
	if repoCount > 0 {
		return fmt.Errorf("%w (%d repository objects found)", ErrStorageHasRepos, repoCount)
	}
	if err := s.cfgStore.UpdateStorages(func(list []config.StorageConfig) ([]config.StorageConfig, error) {
		out := list[:0]
		found := false
		for _, sc := range list {
			if sc.ID == id {
				found = true
				continue
			}
			out = append(out, sc)
		}
		if !found {
			return nil, ErrStorageNotFound
		}
		return out, nil
	}); err != nil {
		return err
	}
	_ = s.cache.Delete(id)
	s.mu.Lock()
	delete(s.entries, id)
	s.mu.Unlock()
	return nil
}

// Refresh reloads a storage's manifest/owner (catalog refresh is separate).
func (s *StorageManager) Refresh(ctx context.Context, id string) (StorageView, error) {
	e, err := s.entry(id)
	if err != nil {
		return StorageView{}, err
	}
	e.probeMu.Lock()
	defer e.probeMu.Unlock()
	if _, err := ReadManifest(ctx, e.snapshot().backend); err != nil {
		merr := manifestClassification(err)
		e.mu.Lock()
		e.lastError = merr.Error()
		e.mu.Unlock()
		return StorageView{}, merr
	}
	e.mu.Lock()
	e.lastError = ""
	e.mu.Unlock()
	return s.viewForEntry(e), nil
}

// WarmProbes starts background probes for connections without a valid verified record.
func (s *StorageManager) WarmProbes(ctx context.Context) {
	s.mu.RLock()
	entries := make([]*storageEntry, 0, len(s.entries))
	for _, e := range s.entries {
		entries = append(entries, e)
	}
	s.mu.RUnlock()
	for _, e := range entries {
		snap := e.snapshot()
		if _, ok := s.cache.Get(snap.id, snap.fingerprint); ok {
			continue
		}
		go func(e *storageEntry) {
			e.probeMu.Lock()
			defer e.probeMu.Unlock()
			snap := e.snapshot()
			if _, ok := s.cache.Get(snap.id, snap.fingerprint); ok {
				return
			}
			_, _ = s.probeEntryLocked(ctx, e)
		}(e)
	}
}

// StorageTargetForTest returns the raw/effective config view for tests.
func (s *StorageManager) storageEntriesSorted() []*storageEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*storageEntry, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// ensure JSON marshalling is referenced (masked config map is JSON-serializable).
var _ = json.Marshal
