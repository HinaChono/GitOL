// Package server wires GitOL's HTTP service layers: REST API, Git Smart HTTP,
// embedded WebUI, authentication and embedded TLS.
package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/core/cache"
	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/core/storage"
	"github.com/HinaChono/GitOL/internal/core/txn"
	"github.com/HinaChono/GitOL/internal/instance"
	"github.com/HinaChono/GitOL/internal/server/auth"
	"github.com/HinaChono/GitOL/internal/server/tlsutil"
	"github.com/HinaChono/GitOL/internal/version"
)

// Options configures a GitOL App instance.
type Options struct {
	ConfigPath  string
	Config      *config.Config
	ConfigStore *config.Store
	Now         func() time.Time
	Logger      *slog.Logger
	// Version overrides version.Version when non-empty.
	Version string
	// StorageBackendFactory overrides storage backend construction (tests/fault injection).
	StorageBackendFactory func(ctx context.Context, rs config.ResolvedStorage) (storage.Backend, error)
}

// App is the composed GitOL service instance.
type App struct {
	cfg       *config.Config
	cfgPath   string
	cfgStore  *config.Store
	dataDir   string
	paths     instance.Paths
	instance  string
	version   string
	now       func() time.Time
	log       *slog.Logger
	authStore *auth.Store
	sessions  *auth.SessionManager
	ipLimiter *auth.RateLimiter
	glLimiter *auth.RateLimiter

	sm         *StorageManager
	repos      *RepoManager
	catalog    *Catalog
	locks      *RepoLocks
	git        *gitx.Runner
	cache      *cache.Layout
	txn        *txn.Manager
	pushSem    chan struct{}
	maxPush    int64
	maxArchive int64
	streamSem  chan struct{}

	cacheMaintMu   sync.Mutex
	lastCacheMaint time.Time
	startedAt      time.Time

	mux     *http.ServeMux
	handler http.Handler

	releaseLock func() error
	releaseOnce sync.Once
	closeErr    error
	bgCtx       context.Context
	bgCancel    context.CancelFunc

	addrMu    sync.RWMutex
	addr      string
	httpSrv   *http.Server
	tlsInfo   tlsutil.Info
	tlsActive bool

	jobs *jobManager
	hub  *eventHub
}

// New loads configuration, acquires the data-directory lock, initializes auth,
// Git, caches and storage connections, and builds the HTTP handler.
func New(opts Options) (*App, error) {
	if opts.ConfigPath == "" {
		return nil, errors.New("server: ConfigPath is required")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	cfg := opts.Config
	if cfg == nil {
		loaded, err := config.Load(opts.ConfigPath)
		if err != nil {
			return nil, err
		}
		cfg = loaded
	}
	if cfg.Server.DefaultOwner == "" {
		cfg.Server.DefaultOwner = config.DefaultOwner
	}
	store := opts.ConfigStore
	if store == nil {
		store = &config.Store{Path: opts.ConfigPath}
	}
	dataDir := cfg.DataDirPath(opts.ConfigPath)
	paths := instance.NewPaths(dataDir)
	if err := instance.EnsureDirs(paths); err != nil {
		return nil, err
	}
	release, err := instance.Acquire(paths)
	if err != nil {
		return nil, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = release()
		}
	}()
	instanceID, err := instance.LoadOrCreateInstanceID(paths)
	if err != nil {
		return nil, err
	}
	authStore, err := auth.OpenStore(paths.AuthFile, now)
	if err != nil {
		if errors.Is(err, auth.ErrNotInitialized) {
			if pw := os.Getenv("GITOL_ADMIN_PASSWORD"); pw != "" {
				authStore, err = auth.InitStore(paths.AuthFile, pw, now)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%w (run `gitol init` first)", err)
		}
	}
	layout := cache.New(paths.CacheDir, cfg.Cache.MaxBytes)
	if err := layout.EnsureDirs(); err != nil {
		return nil, err
	}
	runner, err := gitx.NewRunner(cfg.Git.Binary, cfg.Git.MinVersion, layout.GitHome, layout.TmpDir)
	if err != nil {
		return nil, err
	}
	if err := gitx.EnsureHooks(layout.HooksDir); err != nil {
		return nil, err
	}
	sm, err := NewStorageManager(cfg, store, paths.ProbeCacheFile, StorageManagerOptions{
		DefaultOwner: cfg.Server.DefaultOwner, Now: now, ProbeTimeout: 20 * time.Second,
		BackendFactory: opts.StorageBackendFactory,
	})
	if err != nil {
		return nil, err
	}
	locks := NewRepoLocks()
	txm := txn.NewManager(txn.ManagerOptions{
		Store: sm, InstanceID: instanceID, Now: now,
		LeaseTTL: 60 * time.Second, RenewEvery: 20 * time.Second, WaitLease: 3 * time.Second,
		PollInterval: 100 * time.Millisecond, CreatePollMax: 2 * time.Second,
	})
	bgCtx, bgCancel := context.WithCancel(context.Background())
	ver := opts.Version
	if ver == "" {
		ver = version.Version
	}
	hub := newEventHub()
	jobs := newJobManager(now, hub)
	app := &App{
		jobs: jobs, hub: hub,
		cfg: cfg, cfgPath: opts.ConfigPath, cfgStore: store, dataDir: dataDir, paths: paths,
		instance: instanceID, version: ver, now: now, log: logger, authStore: authStore,
		sessions:  auth.NewSessionManager(7*24*time.Hour, 30*24*time.Hour, now),
		ipLimiter: auth.NewRateLimiter(5, 10*time.Minute, 30*time.Second, 15*time.Minute, now),
		glLimiter: auth.NewRateLimiter(50, 10*time.Minute, 30*time.Second, 15*time.Minute, now),
		sm:        sm, locks: locks, git: runner, cache: layout, txn: txm,
		pushSem: make(chan struct{}, cfg.Server.MaxConcurrentPushes), maxPush: cfg.Server.MaxPushBytes,
		maxArchive: cfg.Server.MaxArchiveBytes, streamSem: make(chan struct{}, maxConcurrentStreams),
		startedAt: now(), releaseLock: release, bgCtx: bgCtx, bgCancel: bgCancel,
	}
	repos := NewRepoManager(sm, txm, runner, paths, layout, instanceID, layout.HooksDir, now, logger, nil)
	if err := repos.Init(context.Background()); err != nil {
		_ = release()
		return nil, err
	}
	app.repos = repos
	app.catalog = NewCatalog(repos)
	repos.event = func(repoID, storageID, action string) {
		ev := map[string]any{"repo_id": repoID, "storage": storageID, "action": action}
		if meta, ok := repos.metaCopy(repoID); ok {
			ev["owner"] = meta.Owner
			ev["name"] = meta.Name
		}
		hub.Broadcast("repo.changed", ev)
	}
	repos.Start(bgCtx)
	go sm.WarmProbes(bgCtx)
	go func() {
		dctx, cancel := context.WithTimeout(bgCtx, 15*time.Second)
		defer cancel()
		_ = repos.DiscoverAll(dctx)
	}()
	if err := layout.CleanTmp(tmpCleanupMaxAge, now()); err != nil {
		logger.Warn("cache tmp cleanup failed", "err", err)
	}
	app.maintainCache("")
	app.buildRouter()
	app.log.Info("gitol app initialized", "instance", instanceID, "git", runner.Version, "storages", len(sm.entries))
	cleanup = false
	return app, nil
}

// Close cancels background work and releases the instance lock. Idempotent and
// safe for concurrent callers.
func (a *App) Close() error {
	a.releaseOnce.Do(func() {
		if a.bgCancel != nil {
			a.bgCancel()
		}
		if a.repos != nil {
			a.repos.Close()
		}
		if a.httpSrv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = a.httpSrv.Shutdown(ctx)
			cancel()
		}
		if a.releaseLock != nil {
			a.closeErr = a.releaseLock()
			a.releaseLock = nil
		}
	})
	return a.closeErr
}

// Handler returns the root HTTP handler (for httptest / serving).
func (a *App) Handler() http.Handler { return a.handler }

func (a *App) buildRouter() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", a.handleHealthz)
	mux.HandleFunc("GET /readyz", a.handleReadyz)
	mux.HandleFunc("GET /{owner}/{repo}/info/refs", a.handleInfoRefs)
	mux.HandleFunc("POST /{owner}/{repo}/git-upload-pack", a.handleUploadPack)
	mux.HandleFunc("POST /{owner}/{repo}/git-receive-pack", a.handleReceivePack)
	a.registerAPIRoutes(mux)
	a.mux = mux
	a.handler = a.wrapMiddleware(uiDispatch(mux))
}

func (a *App) wrapMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				a.log.Error("http panic", "panic", rec, "method", r.Method, "path", r.URL.Path)
				http.Error(w, "internal server error", http.StatusInternalServerError)
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if r.TLS != nil {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *App) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": a.version})
}

func (a *App) readyCheck() error {
	// Config is loaded and admin initialized by construction; verify data dir writability.
	f, err := os.CreateTemp(a.paths.DataDir, ".ready-*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	_ = os.Remove(name)
	return nil
}

func (a *App) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if err := a.readyCheck(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready", "error": "data directory is not writable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready", "version": a.version})
}

// Addr returns the listener address once Start has begun listening.
func (a *App) Addr() string {
	a.addrMu.RLock()
	defer a.addrMu.RUnlock()
	return a.addr
}

// TLSInfo returns the active TLS/post-quantum configuration info.
func (a *App) TLSInfo() tlsutil.Info {
	a.addrMu.RLock()
	defer a.addrMu.RUnlock()
	return a.tlsInfo
}

// buildTLSConfig loads or auto-generates PQ certificates and builds the TLS config.
func (a *App) buildTLSConfig() (*tls.Config, tlsutil.Info, error) {
	if !a.cfg.Server.TLSEnabled {
		return nil, tlsutil.Info{RequirePQ: a.cfg.Server.RequirePQ(), MinTLSVersion: "TLS 1.3", Warnings: []string{"built-in TLS is disabled; use a post-quantum capable reverse proxy or enable server.tls_enabled"}}, nil
	}
	certPath, keyPath := a.cfg.Server.TLSCert, a.cfg.Server.TLSKey
	if certPath == "" && keyPath == "" {
		hosts := []string{"localhost", "127.0.0.1"}
		if u, err := url.Parse(a.cfg.Server.PublicURL); err == nil && u.Hostname() != "" {
			hosts = append([]string{u.Hostname()}, hosts...)
		}
		cp, kp, _, err := tlsutil.EnsureAutoCert(a.dataDir, hosts, tlsutil.DefaultCertDays, a.now())
		if err != nil {
			return nil, tlsutil.Info{}, fmt.Errorf("auto-generate ML-DSA-65 certificate: %w", err)
		}
		certPath, keyPath = cp, kp
		a.log.Info("using auto-generated self-signed ML-DSA-65 certificate", "cert", certPath)
	}
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, tlsutil.Info{}, fmt.Errorf("read tls_cert: %w", err)
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, tlsutil.Info{}, fmt.Errorf("read tls_key: %w", err)
	}
	tlsCfg, info, err := tlsutil.BuildConfig(certPEM, keyPEM, a.cfg.Server.RequirePQ())
	if err != nil {
		return nil, tlsutil.Info{}, err
	}
	for _, w := range info.Warnings {
		a.log.Warn("tls warning", "warning", w)
	}
	return tlsCfg, info, nil
}

// Start listens on server.bind and serves HTTP (or HTTPS when enabled) until
// ctx is canceled or the server fails.
func (a *App) Start(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.cfg.Server.Bind)
	if err != nil {
		return fmt.Errorf("listen %s: %w", a.cfg.Server.Bind, err)
	}
	a.addrMu.Lock()
	a.addr = ln.Addr().String()
	a.addrMu.Unlock()
	tlsCfg, info, err := a.buildTLSConfig()
	if err != nil {
		_ = ln.Close()
		return err
	}
	a.addrMu.Lock()
	a.tlsInfo = info
	a.tlsActive = tlsCfg != nil
	a.addrMu.Unlock()
	a.log.Info("gitol listening", "addr", ln.Addr().String(), "tls", a.tlsActive, "public_url", a.cfg.Server.PublicURL)
	srv := &http.Server{
		Handler:           a.handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
		TLSConfig:         tlsCfg,
	}
	a.httpSrv = srv
	errCh := make(chan error, 1)
	go func() {
		if tlsCfg != nil {
			errCh <- srv.ServeTLS(ln, "", "")
		} else {
			errCh <- srv.Serve(ln)
		}
	}()
	select {
	case <-ctx.Done():
		shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// StorageManager returns the storage manager (used by tests and companion packages).
func (a *App) StorageManager() *StorageManager { return a.sm }
func (a *App) TxnManager() *txn.Manager        { return a.txn }
func (a *App) AuthStore() *auth.Store          { return a.authStore }
func (a *App) Catalog() *Catalog               { return a.catalog }
func (a *App) RepoManager() *RepoManager       { return a.repos }
func (a *App) GitRunner() *gitx.Runner         { return a.git }
func (a *App) CacheLayout() *cache.Layout      { return a.cache }
func (a *App) Config() *config.Config          { return a.cfg }
func (a *App) DataDir() string                 { return a.dataDir }

// storage.Backend compile-time check for StorageManager as txn.Store.
var _ txn.Store = (*StorageManager)(nil)
var _ storage.Gate = (*StorageManager)(nil)

// unused filepath import guard (used by future helpers)
var _ = filepath.Join
