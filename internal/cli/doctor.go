package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/core/gitx"
	"github.com/HinaChono/GitOL/internal/instance"
	"github.com/HinaChono/GitOL/internal/server"
	"github.com/HinaChono/GitOL/internal/server/tlsutil"
	"github.com/HinaChono/GitOL/internal/version"
)

type doctorGit struct {
	Binary     string `json:"binary"`
	Version    string `json:"version,omitempty"`
	MinVersion string `json:"min_version"`
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
}

type doctorDataDir struct {
	Path     string `json:"path"`
	Writable bool   `json:"writable"`
	Locked   bool   `json:"locked"`
	Error    string `json:"error,omitempty"`
}

type doctorCrypto struct {
	GoVersion   string   `json:"go_version"`
	TLSEnabled  bool     `json:"tls_enabled"`
	RequirePQ   bool     `json:"require_pq"`
	TLSVersion  string   `json:"tls_min_version"`
	Curves      []string `json:"curves,omitempty"`
	CertKeyAlgo string   `json:"cert_key_algorithm,omitempty"`
	IsPQCert    bool     `json:"is_pq_cert,omitempty"`
	Policy      string   `json:"policy"`
	Warnings    []string `json:"warnings,omitempty"`
}

type doctorStorage struct {
	ID           string   `json:"id"`
	Type         string   `json:"type"`
	Owner        string   `json:"owner,omitempty"`
	Coordination string   `json:"coordination"`
	Tier         string   `json:"tier,omitempty"`
	Mode         string   `json:"mode,omitempty"`
	State        string   `json:"probe_state"`
	Warnings     []string `json:"warnings,omitempty"`
	Error        string   `json:"error,omitempty"`
}

type doctorReport struct {
	OK         bool              `json:"ok"`
	Version    map[string]string `json:"version"`
	ConfigPath string            `json:"config_path"`
	PublicURL  string            `json:"public_url,omitempty"`
	Bind       string            `json:"bind,omitempty"`
	Git        doctorGit         `json:"git"`
	DataDir    doctorDataDir     `json:"data_dir"`
	Crypto     doctorCrypto      `json:"crypto"`
	Storages   []doctorStorage   `json:"storages"`
	Incomplete []string          `json:"incomplete,omitempty"`
	Warnings   []string          `json:"warnings,omitempty"`
}

func runDoctor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "path to config file")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "gitol doctor: unexpected arguments")
		return 2
	}
	if *configPath == "" {
		*configPath = defaultConfigPath()
	}
	report := doctorReport{
		OK: true, ConfigPath: *configPath,
		Version:  map[string]string{"version": version.Version, "commit": version.Commit, "date": version.Date, "go": runtime.Version()},
		Storages: []doctorStorage{},
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		report.OK = false
		if *asJSON {
			report.Warnings = append(report.Warnings, err.Error())
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(report)
		} else {
			fmt.Fprintf(stderr, "config: ERROR: %v\n", err)
		}
		return 1
	}
	report.PublicURL = cfg.Server.PublicURL
	report.Bind = cfg.Server.Bind
	dataDir := cfg.DataDirPath(*configPath)
	paths := instance.NewPaths(dataDir)

	// Git check
	report.Git = doctorGit{Binary: cfg.Git.Binary, MinVersion: cfg.Git.MinVersion}
	runner, gerr := gitx.NewRunner(cfg.Git.Binary, cfg.Git.MinVersion, filepath.Join(dataDir, "cache", "git-home"), filepath.Join(dataDir, "cache", "tmp"))
	if gerr != nil {
		report.Git.Error = gerr.Error()
		report.OK = false
	} else {
		report.Git.OK = true
		report.Git.Version = runner.Version
		report.Git.Binary = runner.Binary
	}

	// Data dir check
	report.DataDir = doctorDataDir{Path: dataDir}
	if err := instance.EnsureDirs(paths); err != nil {
		report.DataDir.Error = err.Error()
		report.OK = false
	} else {
		f, werr := os.CreateTemp(paths.DataDir, ".doctor-*")
		if werr != nil {
			report.DataDir.Error = werr.Error()
			report.OK = false
		} else {
			name := f.Name()
			f.Close()
			_ = os.Remove(name)
			report.DataDir.Writable = true
		}
		release, lerr := instance.Acquire(paths)
		if lerr == nil {
			_ = release()
		} else if lerr == instance.ErrAlreadyRunning {
			report.DataDir.Locked = true
		} else {
			report.DataDir.Error = lerr.Error()
		}
	}

	// Crypto / TLS check
	report.Crypto = doctorCrypto{GoVersion: runtime.Version(), TLSEnabled: cfg.Server.TLSEnabled, RequirePQ: cfg.Server.RequirePQ(), TLSVersion: "TLS 1.3"}
	if cfg.Server.RequirePQ() {
		report.Crypto.Curves = []string{"X25519MLKEM768"}
		report.Crypto.Policy = "TLS 1.3 only; hybrid post-quantum key exchange X25519MLKEM768 only (no classical fallback)"
	} else {
		report.Crypto.Curves = []string{"X25519MLKEM768", "X25519", "P-256"}
		report.Crypto.Policy = "TLS 1.3 with classical fallback enabled (tls_require_pq=false)"
		report.Crypto.Warnings = append(report.Crypto.Warnings, "tls_require_pq=false enables classical key exchange fallback and weakens post-quantum protection")
	}
	if cfg.Server.TLSEnabled {
		certPEM, keyPEM, cerr := loadDoctorCert(cfg, dataDir)
		if cerr != nil {
			report.Crypto.Warnings = append(report.Crypto.Warnings, cerr.Error())
		} else {
			_, info, berr := tlsutil.BuildConfig(certPEM, keyPEM, cfg.Server.RequirePQ())
			if berr != nil {
				report.Crypto.Warnings = append(report.Crypto.Warnings, berr.Error())
				report.OK = false
			} else {
				report.Crypto.CertKeyAlgo = info.CertKeyAlgorithm
				report.Crypto.IsPQCert = info.IsPQCert
				report.Crypto.Warnings = append(report.Crypto.Warnings, info.Warnings...)
			}
		}
	} else {
		report.Crypto.Warnings = append(report.Crypto.Warnings, "built-in TLS is disabled; production deployments must terminate TLS 1.3 with X25519MLKEM768 at a post-quantum capable reverse proxy or enable server.tls_enabled")
	}

	// Storage checks
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	sm, serr := server.NewStorageManager(cfg, &config.Store{Path: *configPath}, paths.ProbeCacheFile, server.StorageManagerOptions{DefaultOwner: cfg.Server.DefaultOwner, Now: time.Now, ProbeTimeout: 15 * time.Second})
	if serr != nil {
		report.OK = false
		report.Warnings = append(report.Warnings, "storage manager: "+serr.Error())
	} else {
		views := sm.ListViews(ctx)
		for _, v := range views {
			ds := doctorStorage{ID: v.ID, Type: v.Type, Coordination: v.Coordination}
			res, perr := sm.ProbeSaved(ctx, v.ID)
			view, _ := sm.View(ctx, v.ID)
			ds.State = view.Probe.State
			if perr != nil {
				ds.Error = perr.Error()
				report.OK = false
			} else {
				ds.Tier = string(res.Tier)
				ds.Mode = string(res.PreferredMode)
				if v.Coordination == "single-writer" {
					ds.Mode = "single-writer"
				}
				ds.Warnings = res.Warnings
				if res.Tier == "limited" && v.Coordination != "single-writer" {
					ds.Error = "storage is limited but coordination is auto (writes are refused until coordination=single-writer is set explicitly)"
					report.OK = false
				}
			}
			report.Storages = append(report.Storages, ds)
		}

	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
	} else {
		printDoctorHuman(stdout, report)
	}
	if !report.OK {
		return 1
	}
	return 0
}

func loadDoctorCert(cfg *config.Config, dataDir string) ([]byte, []byte, error) {
	certPath, keyPath := cfg.Server.TLSCert, cfg.Server.TLSKey
	if certPath == "" && keyPath == "" {
		// auto-generated certificate expected at data_dir/tls; do not generate in doctor.
		cp, kp := filepath.Join(dataDir, "tls", "cert.pem"), filepath.Join(dataDir, "tls", "key.pem")
		if _, err := os.Stat(cp); err == nil {
			if _, err2 := os.Stat(kp); err2 == nil {
				certPath, keyPath = cp, kp
			}
		}
		if certPath == "" {
			return nil, nil, fmt.Errorf("auto-generated ML-DSA-65 certificate will be created on first serve at %s", filepath.Join(dataDir, "tls"))
		}
	}
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read tls_cert: %w", err)
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read tls_key: %w", err)
	}
	return certPEM, keyPEM, nil
}

func printDoctorHuman(w io.Writer, r doctorReport) {
	status := "OK"
	if !r.OK {
		status = "PROBLEMS FOUND"
	}
	fmt.Fprintf(w, "GitOL doctor: %s\n", status)
	fmt.Fprintf(w, "  version: %s (commit %s)  go: %s\n", r.Version["version"], r.Version["commit"], r.Version["go"])
	fmt.Fprintf(w, "  config:  %s\n", r.ConfigPath)
	fmt.Fprintf(w, "  public:  %s (bind %s)\n", r.PublicURL, r.Bind)
	if r.Git.OK {
		fmt.Fprintf(w, "  git:     OK %s (%s)\n", r.Git.Version, r.Git.Binary)
	} else {
		fmt.Fprintf(w, "  git:     ERROR %s\n", r.Git.Error)
	}
	fmt.Fprintf(w, "  data:    %s writable=%v locked=%v", r.DataDir.Path, r.DataDir.Writable, r.DataDir.Locked)
	if r.DataDir.Error != "" {
		fmt.Fprintf(w, " error=%s", r.DataDir.Error)
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  crypto:  %s\n", r.Crypto.Policy)
	if r.Crypto.CertKeyAlgo != "" {
		fmt.Fprintf(w, "  cert:    %s pq=%v\n", r.Crypto.CertKeyAlgo, r.Crypto.IsPQCert)
	}
	for _, wmsg := range r.Crypto.Warnings {
		fmt.Fprintf(w, "  warning: %s\n", wmsg)
	}
	for _, s := range r.Storages {
		line := fmt.Sprintf("  storage: %s (%s) owner=%s coordination=%s tier=%s mode=%s state=%s", s.ID, s.Type, s.Owner, s.Coordination, s.Tier, s.Mode, s.State)
		fmt.Fprintln(w, strings.TrimSpace(line))
		if s.Error != "" {
			fmt.Fprintf(w, "    error: %s\n", s.Error)
		}
		for _, sw := range s.Warnings {
			fmt.Fprintf(w, "    warning: %s\n", sw)
		}
	}
	if len(r.Incomplete) > 0 {
		fmt.Fprintln(w, "  incomplete/corrupt:")
		for _, i := range r.Incomplete {
			fmt.Fprintf(w, "    - %s\n", i)
		}
	}
	for _, wm := range r.Warnings {
		fmt.Fprintf(w, "  note: %s\n", wm)
	}
}
