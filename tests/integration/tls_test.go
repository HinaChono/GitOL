//go:build integration

package integration_test

import (
	"context"
	"crypto/mldsa"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/instance"
	"github.com/HinaChono/GitOL/internal/server"
	"github.com/HinaChono/GitOL/internal/server/auth"
)

func startTLSInstance(t *testing.T, requirePQ bool) string {
	t.Helper()
	base := t.TempDir()
	addr := freeAddr(t)
	cfgPath := filepath.Join(base, "gitol.toml")
	cfg := config.Default()
	cfg.Server.Bind = addr
	cfg.Server.PublicURL = "https://" + addr
	cfg.Server.DataDir = "./data"
	cfg.Server.TLSEnabled = true
	cfg.Server.TLSRequirePQ = &requirePQ
	if err := config.SaveNew(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := instance.NewPaths(loaded.DataDirPath(cfgPath))
	if err := instance.EnsureDirs(paths); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.InitStore(paths.AuthFile, "integration-tls-pw-0001", time.Now); err != nil {
		t.Fatal(err)
	}
	app, err := server.New(server.Options{
		ConfigPath:  cfgPath,
		Config:      loaded,
		ConfigStore: &config.Store{Path: cfgPath},
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:     "0.0.1-integration",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- app.Start(ctx) }()
	deadline := time.Now().Add(15 * time.Second)
	for app.Addr() == "" {
		select {
		case err := <-errCh:
			cancel()
			t.Fatalf("TLS server exited before listening: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("timed out waiting for TLS listener")
		}
	}
	t.Cleanup(func() {
		cancel()
		_ = app.Close()
		select {
		case <-errCh:
		case <-time.After(5 * time.Second):
		}
	})
	info := app.TLSInfo()
	if !info.IsPQCert || !strings.Contains(info.CertKeyAlgorithm, "ML-DSA-65") {
		t.Fatalf("auto-generated certificate is not ML-DSA-65: %+v", info)
	}
	return "https://" + app.Addr()
}

func TestStrictPQTLSAppStart(t *testing.T) {
	baseURL := startTLSInstance(t, true)

	var negotiatedCurve tls.CurveID
	seenCert := false
	pqTransport := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS13,
			CurvePreferences:   []tls.CurveID{tls.X25519MLKEM768},
			InsecureSkipVerify: true, // self-signed; certificate is inspected below
			VerifyConnection: func(cs tls.ConnectionState) error {
				if cs.Version != tls.VersionTLS13 {
					return fmt.Errorf("unexpected TLS version %x", cs.Version)
				}
				if len(cs.PeerCertificates) == 0 {
					return errors.New("no peer certificate")
				}
				pub, ok := cs.PeerCertificates[0].PublicKey.(*mldsa.PublicKey)
				if !ok {
					return fmt.Errorf("certificate key is %T, want *mldsa.PublicKey", cs.PeerCertificates[0].PublicKey)
				}
				if pub.Parameters() != mldsa.MLDSA65() {
					return fmt.Errorf("certificate parameters = %v, want ML-DSA-65", pub.Parameters())
				}
				seenCert = true
				negotiatedCurve = cs.CurveID
				return nil
			},
		},
	}
	client := &http.Client{Transport: pqTransport, Timeout: 10 * time.Second}
	defer pqTransport.CloseIdleConnections()

	res, err := client.Get(baseURL + "/healthz")
	if err != nil {
		t.Fatalf("PQ HTTPS healthz: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), `"status":"ok"`) {
		t.Fatalf("healthz = %d %s", res.StatusCode, body)
	}
	if !seenCert {
		t.Fatal("VerifyConnection did not run")
	}
	if negotiatedCurve != tls.X25519MLKEM768 {
		t.Fatalf("negotiated curve = %v, want X25519MLKEM768", negotiatedCurve)
	}

	// The embedded web UI is served over the same post-quantum TLS channel.
	res, err = client.Get(baseURL + "/ui/")
	if err != nil {
		t.Fatalf("PQ HTTPS /ui/: %v", err)
	}
	uiBody, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(uiBody), `id="root"`) {
		t.Fatalf("/ui/ = %d (body %d bytes)", res.StatusCode, len(uiBody))
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Fatalf("CSP = %q", csp)
	}

	// A client offering only classical groups must be rejected by strict PQ mode.
	classicalTransport := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS13,
			CurvePreferences:   []tls.CurveID{tls.X25519, tls.CurveP256},
			InsecureSkipVerify: true,
		},
	}
	defer classicalTransport.CloseIdleConnections()
	classical := &http.Client{Transport: classicalTransport, Timeout: 10 * time.Second}
	if res, err := classical.Get(baseURL + "/healthz"); err == nil {
		_ = res.Body.Close()
		t.Fatal("classical-only TLS client unexpectedly connected to strict PQ server")
	}
}

func TestTLSFallbackWarnsWhenPQDisabled(t *testing.T) {
	baseURL := startTLSInstance(t, false)
	classicalTransport := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS13,
			CurvePreferences:   []tls.CurveID{tls.X25519},
			InsecureSkipVerify: true,
		},
	}
	defer classicalTransport.CloseIdleConnections()
	client := &http.Client{Transport: classicalTransport, Timeout: 10 * time.Second}
	res, err := client.Get(baseURL + "/healthz")
	if err != nil {
		t.Fatalf("classical client with tls_require_pq=false: %v", err)
	}
	_ = res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("healthz = %d", res.StatusCode)
	}
}
