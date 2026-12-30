package cli

import (
	"bytes"
	"crypto/mldsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/instance"
	"github.com/HinaChono/GitOL/internal/server/auth"
)

const testPW = "gitol-test-pw-0001"

func runCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Run(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestVersionCommand(t *testing.T) {
	code, out, _ := runCLI(t, "", "version")
	if code != 0 || !strings.Contains(out, "gitol ") {
		t.Fatalf("version: code=%d out=%q", code, out)
	}
}

func TestInitCreatesConfigAuthAndDirs(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "gitol.toml")
	code, out, errOut := runCLI(t, testPW+"\n",
		"init", "--config", cfgPath, "--data-dir", "./data", "--owner", "alice",
		"--public-url", "http://127.0.0.1:7280", "--password-stdin")
	if code != 0 {
		t.Fatalf("init failed: code=%d out=%s err=%s", code, out, errOut)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Server.DefaultOwner != "alice" || cfg.Server.DataDir != "./data" {
		t.Fatalf("config fields wrong: %+v", cfg.Server)
	}
	if !cfg.Server.RequirePQ() {
		t.Fatal("tls_require_pq should default true")
	}
	paths := instance.NewPaths(cfg.DataDirPath(cfgPath))
	store, err := auth.OpenStore(paths.AuthFile, time.Now)
	if err != nil {
		t.Fatalf("open auth: %v", err)
	}
	if err := store.VerifyPassword(testPW); err != nil {
		t.Fatalf("password verify: %v", err)
	}
	if _, err := os.Stat(paths.InstanceIDFile); err != nil {
		t.Fatalf("instance id missing: %v", err)
	}
	if fi, err := os.Stat(cfgPath); err != nil || fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("config permissions: %v %v", fi, err)
	}
	// refuses overwrite without --force
	code, _, _ = runCLI(t, testPW+"\n", "init", "--config", cfgPath, "--password-stdin")
	if code == 0 {
		t.Fatal("init should refuse overwriting existing config")
	}
	code, _, errOut = runCLI(t, testPW+"\n", "init", "--config", cfgPath, "--password-stdin", "--force", "--data-dir", "./data")
	if code != 0 {
		t.Fatalf("init --force failed: %s", errOut)
	}
	// short password rejected
	cfgPath2 := filepath.Join(dir, "short.toml")
	code, _, _ = runCLI(t, "short\n", "init", "--config", cfgPath2, "--password-stdin")
	if code == 0 {
		t.Fatal("init should reject short passwords")
	}
}

func TestPasswdResetsPasswordAndTokensOffline(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "gitol.toml")
	if code, _, errOut := runCLI(t, testPW+"\n", "init", "--config", cfgPath, "--password-stdin"); code != 0 {
		t.Fatalf("init failed: %s", errOut)
	}
	cfg, _ := config.Load(cfgPath)
	paths := instance.NewPaths(cfg.DataDirPath(cfgPath))
	store, _ := auth.OpenStore(paths.AuthFile, time.Now)
	_, _, err := store.CreateToken("test", []auth.Scope{auth.ScopeRead})
	if err != nil {
		t.Fatal(err)
	}
	newPW := "gitol-test-pw-0002"
	code, _, errOut := runCLI(t, newPW+"\n", "passwd", "--config", cfgPath, "--password-stdin")
	if code != 0 {
		t.Fatalf("passwd failed: %s", errOut)
	}
	store2, err := auth.OpenStore(paths.AuthFile, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if err := store2.VerifyPassword(newPW); err != nil {
		t.Fatalf("new password invalid: %v", err)
	}
	if err := store2.VerifyPassword(testPW); err == nil {
		t.Fatal("old password should be invalid")
	}
	if len(store2.ListTokens()) != 0 {
		t.Fatal("passwd must revoke all tokens")
	}
	// With service running (lock held), passwd must refuse.
	release, err := instance.Acquire(paths)
	if err != nil {
		t.Fatal(err)
	}
	code, _, _ = runCLI(t, newPW+"\n", "passwd", "--config", cfgPath, "--password-stdin")
	if code == 0 {
		t.Fatal("passwd should refuse while instance lock is held")
	}
	release()
}

func TestTLSGenerateCommand(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	code, out, errOut := runCLI(t, "", "tls", "generate", "--host", "localhost", "--host", "127.0.0.1", "--cert", certPath, "--key", keyPath, "--days", "30")
	if code != 0 {
		t.Fatalf("tls generate failed: %s %s", out, errOut)
	}
	if !strings.Contains(out, "ML-DSA-65") {
		t.Fatalf("output does not mention ML-DSA-65: %s", out)
	}
	keyStat, err := os.Stat(keyPath)
	if err != nil || keyStat.Mode().Perm()&0o077 != 0 {
		t.Fatalf("key permissions: %v %v", keyStat, err)
	}
	certPEM, _ := os.ReadFile(certPath)
	keyPEM, _ := os.ReadFile(keyPath)
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(pair.Certificate[0])
	if _, ok := leaf.PublicKey.(*mldsa.PublicKey); !ok {
		t.Fatalf("cert public key = %T", leaf.PublicKey)
	}
	// refuses overwrite without force
	code, _, _ = runCLI(t, "", "tls", "generate", "--host", "localhost", "--cert", certPath, "--key", keyPath)
	if code == 0 {
		t.Fatal("tls generate should refuse existing files")
	}
}

func TestUnknownCommandFails(t *testing.T) {
	if code, _, _ := runCLI(t, "", "frobnicate"); code == 0 {
		t.Fatal("unknown command should fail")
	}
}

func TestDoctorJSONHealthy(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "gitol.toml")
	if code, _, errOut := runCLI(t, testPW+"\n", "init", "--config", cfgPath, "--password-stdin"); code != 0 {
		t.Fatalf("init failed: %s", errOut)
	}
	code, out, errOut := runCLI(t, "", "doctor", "--config", cfgPath, "--json")
	if code != 0 {
		t.Fatalf("doctor exited %d: out=%s err=%s", code, out, errOut)
	}
	var rep struct {
		OK  bool `json:"ok"`
		Git struct {
			OK      bool   `json:"ok"`
			Version string `json:"version"`
		} `json:"git"`
		Crypto struct {
			RequirePQ     bool     `json:"require_pq"`
			Curves        []string `json:"curves"`
			MinTLSVersion string   `json:"tls_min_version"`
		} `json:"crypto"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("doctor JSON invalid: %v\n%s", err, out)
	}
	if !rep.OK || !rep.Git.OK || rep.Git.Version == "" || !rep.Crypto.RequirePQ || rep.Crypto.MinTLSVersion != "TLS 1.3" || len(rep.Crypto.Curves) != 1 || rep.Crypto.Curves[0] != "X25519MLKEM768" {
		t.Fatalf("doctor report = %+v", rep)
	}
	// Missing config => exit 1
	if code, _, _ := runCLI(t, "", "doctor", "--config", filepath.Join(dir, "nope.toml")); code == 0 {
		t.Fatal("doctor missing config should exit non-zero")
	}
}
