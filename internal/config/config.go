// Package config loads, validates and persists GitOL instance configuration.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

const (
	DefaultBind            = "127.0.0.1:7280"
	DefaultPublicURL       = "http://127.0.0.1:7280"
	DefaultOwner           = "gitol"
	DefaultGitBinary       = "git"
	DefaultMinGitVersion   = "2.40"
	DefaultCacheMax        = int64(1 << 30)
	DefaultMaxPushBytes    = int64(2 << 30) // 2 GiB
	DefaultMaxArchiveBytes = int64(1 << 30) // 1 GiB
	DefaultMaxPushes       = 4
)

var (
	storageIDRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	ownerRe        = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,37}[a-z0-9])?$`)
	envRe          = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	reservedOwners = map[string]bool{
		"api": true, "ui": true, "healthz": true, "readyz": true, "assets": true,
	}
)

// Config is the root configuration. StorageConfig strings are kept raw (with
// ${ENV} placeholders) so saving the file never leaks resolved secrets.
type Config struct {
	Server   ServerConfig    `toml:"server"`
	Git      GitConfig       `toml:"git"`
	Cache    CacheConfig     `toml:"cache"`
	Storages []StorageConfig `toml:"storages,omitempty"`
}

type ServerConfig struct {
	Bind                string   `toml:"bind"`
	PublicURL           string   `toml:"public_url"`
	DefaultOwner        string   `toml:"default_owner"`
	DataDir             string   `toml:"data_dir"`
	AllowedOrigins      []string `toml:"allowed_origins,omitempty"`
	TLSEnabled          bool     `toml:"tls_enabled"`
	TLSCert             string   `toml:"tls_cert"`
	TLSKey              string   `toml:"tls_key"`
	TLSRequirePQ        *bool    `toml:"tls_require_pq"`
	MaxPushBytes        int64    `toml:"max_push_bytes"`
	MaxArchiveBytes     int64    `toml:"max_archive_bytes"`
	MaxConcurrentPushes int      `toml:"max_concurrent_pushes"`
}

// RequirePQ reports whether classical TLS key-exchange fallback is disabled.
// It defaults to true when unset.
func (s ServerConfig) RequirePQ() bool {
	if s.TLSRequirePQ == nil {
		return true
	}
	return *s.TLSRequirePQ
}

type GitConfig struct {
	Binary     string `toml:"binary"`
	MinVersion string `toml:"min_version"`
}

type CacheConfig struct {
	MaxBytes int64 `toml:"max_bytes"`
}

// StorageConfig is the raw per-connection configuration stored in the config file.
type StorageConfig struct {
	ID           string `toml:"id"`
	Type         string `toml:"type"`
	Description  string `toml:"description,omitempty"`
	Coordination string `toml:"coordination,omitempty"`

	// S3 / S3-compatible fields.
	Endpoint     string `toml:"endpoint,omitempty"`
	Region       string `toml:"region,omitempty"`
	Bucket       string `toml:"bucket,omitempty"`
	Prefix       string `toml:"prefix,omitempty"`
	PathStyle    *bool  `toml:"path_style,omitempty"`
	AccessKey    string `toml:"access_key,omitempty"`
	SecretKey    string `toml:"secret_key,omitempty"`
	SessionToken string `toml:"session_token,omitempty"`

	// WebDAV fields.
	URL      string `toml:"url,omitempty"`
	Username string `toml:"username,omitempty"`
	Password string `toml:"password,omitempty"`
	CACert   string `toml:"ca_cert,omitempty"`
}

// ResolvedStorage is the effective, environment-expanded storage connection.
type ResolvedStorage struct {
	ID           string
	Type         string
	Description  string
	Coordination string // "auto" or "single-writer"

	Endpoint     string
	Region       string
	Bucket       string
	Prefix       string
	PathStyle    bool
	AccessKey    string
	SecretKey    string
	SessionToken string

	URL      string
	Username string
	Password string
	CACert   string
}

// Fingerprint returns a deterministic SHA-256 hex digest of the effective
// connection config including credentials. Raw secrets are never persisted.
func (r ResolvedStorage) Fingerprint() (string, error) {
	canonical := struct {
		ID           string `json:"id"`
		Type         string `json:"type"`
		Coordination string `json:"coordination"`
		Endpoint     string `json:"endpoint"`
		Region       string `json:"region"`
		Bucket       string `json:"bucket"`
		Prefix       string `json:"prefix"`
		PathStyle    bool   `json:"path_style"`
		AccessKey    string `json:"access_key"`
		SecretKey    string `json:"secret_key"`
		SessionToken string `json:"session_token"`
		URL          string `json:"url"`
		Username     string `json:"username"`
		Password     string `json:"password"`
		CACert       string `json:"ca_cert"`
	}{
		ID: r.ID, Type: r.Type, Coordination: r.Coordination,
		Endpoint: r.Endpoint, Region: r.Region, Bucket: r.Bucket, Prefix: r.Prefix, PathStyle: r.PathStyle,
		AccessKey: r.AccessKey, SecretKey: r.SecretKey, SessionToken: r.SessionToken,
		URL: r.URL, Username: r.Username, Password: r.Password, CACert: r.CACert,
	}
	b, err := json.Marshal(canonical)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// Default returns a configuration populated with production defaults.
func Default() *Config {
	requirePQ := true
	return &Config{
		Server: ServerConfig{
			Bind:                DefaultBind,
			PublicURL:           DefaultPublicURL,
			DefaultOwner:        DefaultOwner,
			DataDir:             "./data",
			TLSRequirePQ:        &requirePQ,
			MaxPushBytes:        DefaultMaxPushBytes,
			MaxArchiveBytes:     DefaultMaxArchiveBytes,
			MaxConcurrentPushes: DefaultMaxPushes,
		},
		Git: GitConfig{
			Binary:     DefaultGitBinary,
			MinVersion: DefaultMinGitVersion,
		},
		Cache: CacheConfig{MaxBytes: DefaultCacheMax},
	}
}

// Load reads a TOML config file, applies env overrides and validates it.
func Load(path string) (*Config, error) {
	cfg, err := loadRaw(path)
	if err != nil {
		return nil, err
	}
	if v := os.Getenv("GITOL_SERVER_BIND"); v != "" {
		cfg.Server.Bind = v
	}
	if v := os.Getenv("GITOL_PUBLIC_URL"); v != "" {
		cfg.Server.PublicURL = v
	}
	if v := os.Getenv("GITOL_DATA_DIR"); v != "" {
		cfg.Server.DataDir = v
	}
	if err := cfg.validate(true); err != nil {
		return nil, err
	}
	return cfg, nil
}

// loadRaw decodes the file into defaults without env overrides or resolution.
func loadRaw(path string) (*Config, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("config file %s: %w", path, err)
	}
	cfg := Default()
	md, err := toml.DecodeFile(path, cfg)
	if err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		// Unknown keys are ignored for forward compatibility; callers may log them.
		_ = undecoded
	}
	cfg.normalize()
	return cfg, nil
}

func (c *Config) normalize() {
	c.Server.Bind = strings.TrimSpace(c.Server.Bind)
	if c.Server.Bind == "" {
		c.Server.Bind = DefaultBind
	}
	if c.Server.DefaultOwner == "" {
		c.Server.DefaultOwner = DefaultOwner
	}
	if c.Server.DataDir == "" {
		c.Server.DataDir = "./data"
	}
	if c.Server.TLSRequirePQ == nil {
		v := true
		c.Server.TLSRequirePQ = &v
	}
	if c.Server.MaxPushBytes <= 0 {
		c.Server.MaxPushBytes = DefaultMaxPushBytes
	}
	if c.Server.MaxConcurrentPushes <= 0 {
		c.Server.MaxConcurrentPushes = DefaultMaxPushes
	}
	if c.Server.PublicURL == "" {
		c.Server.PublicURL = DefaultPublicURL
	}
	c.Server.PublicURL = strings.TrimRight(strings.TrimSpace(c.Server.PublicURL), "/")
	if c.Git.Binary == "" {
		c.Git.Binary = DefaultGitBinary
	}
	if c.Git.MinVersion == "" {
		c.Git.MinVersion = DefaultMinGitVersion
	}
	if c.Cache.MaxBytes <= 0 {
		c.Cache.MaxBytes = DefaultCacheMax
	}
	for i := range c.Storages {
		c.Storages[i].normalize()
	}
}

// Validate checks structural and resolved configuration.
func (c *Config) Validate() error { return c.validate(true) }

func (c *Config) validate(resolveEnv bool) error {
	if _, err := parseOriginURL(c.Server.PublicURL); err != nil {
		return fmt.Errorf("server.public_url: %w", err)
	}
	if err := ValidateOwner(c.Server.DefaultOwner); err != nil {
		return fmt.Errorf("server.default_owner: %w", err)
	}
	if strings.TrimSpace(c.Server.DataDir) == "" {
		return fmt.Errorf("server.data_dir must not be empty")
	}
	if c.Server.TLSEnabled {
		if (c.Server.TLSCert == "") != (c.Server.TLSKey == "") {
			return fmt.Errorf("server.tls_cert and server.tls_key must be set together")
		}
	}
	if c.Server.MaxPushBytes <= 0 {
		return fmt.Errorf("server.max_push_bytes must be positive")
	}
	if c.Server.MaxArchiveBytes <= 0 {
		return fmt.Errorf("server.max_archive_bytes must be positive")
	}
	if c.Server.MaxConcurrentPushes <= 0 {
		return fmt.Errorf("server.max_concurrent_pushes must be positive")
	}
	if c.Cache.MaxBytes <= 0 {
		return fmt.Errorf("cache.max_bytes must be positive")
	}
	for _, o := range c.Server.AllowedOrigins {
		if _, err := parseOriginURL(o); err != nil {
			return fmt.Errorf("server.allowed_origins: %w", err)
		}
	}
	seenRoots := map[string]string{}
	for _, sc := range c.Storages {
		rs, err := sc.resolve(resolveEnv)
		if err != nil {
			return err
		}
		ident := StorageRootIdentity(rs)
		if other, dup := seenRoots[ident]; dup && other != sc.ID {
			return fmt.Errorf("storages %q and %q point to the same storage root", other, sc.ID)
		}
		seenRoots[ident] = sc.ID
	}
	seen := map[string]bool{}
	for _, sc := range c.Storages {
		if seen[sc.ID] {
			return fmt.Errorf("storage id %q is duplicated", sc.ID)
		}
		seen[sc.ID] = true
	}
	return nil
}

// ValidateOwner checks owner slug rules (lowercase alphanumeric + hyphen, not reserved).
func ValidateOwner(owner string) error {
	if !ownerRe.MatchString(owner) {
		return fmt.Errorf("invalid owner %q: must match %s", owner, ownerRe.String())
	}
	if reservedOwners[owner] {
		return fmt.Errorf("invalid owner %q: reserved name", owner)
	}
	return nil
}

// parseOriginURL requires http/https, a host, no userinfo/query/fragment and
// an empty or "/" path (no subpath deployment).
func parseOriginURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("URL %q must use http or https", raw)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("URL %q must include a host", raw)
	}
	if u.User != nil {
		return nil, fmt.Errorf("URL %q must not include userinfo", raw)
	}
	if u.Path != "" && u.Path != "/" {
		return nil, fmt.Errorf("URL %q must not contain a path prefix (root-path deployment only)", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("URL %q must not contain query or fragment", raw)
	}
	return u, nil
}

// DataDirPath resolves data_dir relative to the config file directory.
func (c *Config) DataDirPath(configPath string) string {
	if filepath.IsAbs(c.Server.DataDir) {
		return filepath.Clean(c.Server.DataDir)
	}
	base := filepath.Dir(configPath)
	return filepath.Clean(filepath.Join(base, c.Server.DataDir))
}

// StorageRootIdentity returns a canonical identifier for the storage root a
// resolved connection points at. Two connections with the same identity would
// expose the same repositories twice, so they are rejected in configuration,
// Add and Update.
func StorageRootIdentity(rs ResolvedStorage) string {
	switch rs.Type {
	case "webdav":
		u, err := url.Parse(strings.TrimSpace(rs.URL))
		if err != nil || u.Host == "" {
			return "webdav|" + strings.TrimRight(strings.TrimSpace(rs.URL), "/")
		}
		scheme := strings.ToLower(u.Scheme)
		host := strings.ToLower(u.Host)
		if (scheme == "https" && strings.HasSuffix(host, ":443")) || (scheme == "http" && strings.HasSuffix(host, ":80")) {
			if idx := strings.LastIndex(host, ":"); idx > 0 {
				host = host[:idx]
			}
		}
		p := strings.TrimRight(path.Clean("/"+u.Path), "/")
		return "webdav|" + scheme + "://" + host + p
	case "s3":
		ep := strings.TrimRight(strings.ToLower(strings.TrimSpace(rs.Endpoint)), "/")
		return "s3|" + ep + "|" + strings.TrimSpace(rs.Bucket) + "|" + strings.Trim(strings.TrimSpace(rs.Prefix), "/")
	default:
		return rs.Type + "|" + rs.ID
	}
}

// ResolveStorages returns effective storage configs with env vars expanded and validated.
func (c *Config) ResolveStorages() ([]ResolvedStorage, error) {
	out := make([]ResolvedStorage, 0, len(c.Storages))
	for _, sc := range c.Storages {
		rs, err := sc.resolve(true)
		if err != nil {
			return nil, err
		}
		out = append(out, rs)
	}
	return out, nil
}

func (sc *StorageConfig) normalize() {
	sc.ID = strings.TrimSpace(sc.ID)
	sc.Type = strings.ToLower(strings.TrimSpace(sc.Type))
	if sc.Coordination == "" {
		sc.Coordination = "auto"
	}
	sc.Coordination = strings.ToLower(strings.TrimSpace(sc.Coordination))
	sc.Prefix = strings.Trim(strings.TrimSpace(sc.Prefix), "/")
	sc.Endpoint = strings.TrimRight(strings.TrimSpace(sc.Endpoint), "/")
	sc.URL = strings.TrimRight(strings.TrimSpace(sc.URL), "/")
}

func (sc StorageConfig) resolve(expand bool) (ResolvedStorage, error) {
	c := sc
	c.normalize()
	if !storageIDRe.MatchString(c.ID) {
		return ResolvedStorage{}, fmt.Errorf("storage id %q: must match %s", c.ID, storageIDRe.String())
	}
	if c.Coordination != "auto" && c.Coordination != "single-writer" {
		return ResolvedStorage{}, fmt.Errorf("storage %q: coordination must be auto or single-writer", c.ID)
	}
	if len(c.Description) > 200 {
		return ResolvedStorage{}, fmt.Errorf("storage %q: description too long", c.ID)
	}
	interp := func(name, v string) (string, error) {
		if !expand {
			return v, nil
		}
		return expandEnv(v, c.ID+"."+name)
	}
	var err error
	rs := ResolvedStorage{ID: c.ID, Type: c.Type, Description: c.Description, Coordination: c.Coordination}
	switch c.Type {
	case "s3":
		if rs.Endpoint, err = interp("endpoint", c.Endpoint); err != nil {
			return ResolvedStorage{}, err
		}
		if rs.Region, err = interp("region", c.Region); err != nil {
			return ResolvedStorage{}, err
		}
		if rs.Bucket, err = interp("bucket", c.Bucket); err != nil {
			return ResolvedStorage{}, err
		}
		if rs.Prefix, err = interp("prefix", c.Prefix); err != nil {
			return ResolvedStorage{}, err
		}
		rs.Prefix = strings.Trim(rs.Prefix, "/")
		if rs.AccessKey, err = interp("access_key", c.AccessKey); err != nil {
			return ResolvedStorage{}, err
		}
		if rs.SecretKey, err = interp("secret_key", c.SecretKey); err != nil {
			return ResolvedStorage{}, err
		}
		if rs.SessionToken, err = interp("session_token", c.SessionToken); err != nil {
			return ResolvedStorage{}, err
		}
		if rs.Endpoint == "" || rs.Region == "" || rs.Bucket == "" || rs.AccessKey == "" || rs.SecretKey == "" {
			return ResolvedStorage{}, fmt.Errorf("storage %q (s3): endpoint, region, bucket, access_key and secret_key are required", c.ID)
		}
		if _, err := parseHTTPURL(rs.Endpoint); err != nil {
			return ResolvedStorage{}, fmt.Errorf("storage %q endpoint: %w", c.ID, err)
		}
		rs.PathStyle = true
		if c.PathStyle != nil {
			rs.PathStyle = *c.PathStyle
		}
	case "webdav":
		if rs.URL, err = interp("url", c.URL); err != nil {
			return ResolvedStorage{}, err
		}
		if rs.Username, err = interp("username", c.Username); err != nil {
			return ResolvedStorage{}, err
		}
		if rs.Password, err = interp("password", c.Password); err != nil {
			return ResolvedStorage{}, err
		}
		if rs.CACert, err = interp("ca_cert", c.CACert); err != nil {
			return ResolvedStorage{}, err
		}
		if rs.URL == "" {
			return ResolvedStorage{}, fmt.Errorf("storage %q (webdav): url is required", c.ID)
		}
		if _, err := parseHTTPURL(rs.URL); err != nil {
			return ResolvedStorage{}, fmt.Errorf("storage %q url: %w", c.ID, err)
		}
	default:
		return ResolvedStorage{}, fmt.Errorf("storage %q: unsupported type %q (want s3 or webdav)", c.ID, c.Type)
	}
	return rs, nil
}

func parseHTTPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("URL %q must be http(s) with a host", raw)
	}
	return u, nil
}

func expandEnv(s, field string) (string, error) {
	var missing []string
	out := envRe.ReplaceAllStringFunc(s, func(m string) string {
		name := envRe.FindStringSubmatch(m)[1]
		val, ok := os.LookupEnv(name)
		if !ok {
			missing = append(missing, name)
			return m
		}
		return val
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("%s references unset environment variable(s): %s", field, strings.Join(missing, ", "))
	}
	return out, nil
}

// Resolve expands env placeholders and validates this storage config.
func (sc StorageConfig) Resolve() (ResolvedStorage, error) { return sc.resolve(true) }

// Normalize normalizes raw storage fields (id/type/coordination/prefix/urls) in place.
func (sc *StorageConfig) Normalize() { sc.normalize() }
