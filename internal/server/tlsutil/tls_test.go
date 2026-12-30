package tlsutil

import (
	"crypto/mldsa"
	"crypto/tls"
	"crypto/x509"
	"net"
	"strings"
	"testing"
	"time"
)

func TestBuildConfigStrictPQ(t *testing.T) {
	certPEM, keyPEM, err := GeneratePQCert([]string{"localhost", "127.0.0.1", "gitol.example.com"}, 30, time.Now())
	if err != nil {
		t.Fatalf("GeneratePQCert: %v", err)
	}
	cfg, info, err := BuildConfig(certPEM, keyPEM, true)
	if err != nil {
		t.Fatalf("BuildConfig: %v", err)
	}
	if cfg.MinVersion != tls.VersionTLS13 {
		t.Fatalf("MinVersion = %x, want TLS1.3", cfg.MinVersion)
	}
	if len(cfg.CurvePreferences) != 1 || cfg.CurvePreferences[0] != tls.X25519MLKEM768 {
		t.Fatalf("CurvePreferences = %v, want [X25519MLKEM768]", cfg.CurvePreferences)
	}
	if !info.IsPQCert || !strings.Contains(info.CertKeyAlgorithm, "ML-DSA-65") {
		t.Fatalf("info = %+v, want ML-DSA-65", info)
	}
	if !info.RequirePQ || len(info.Warnings) != 0 {
		t.Fatalf("unexpected info warnings: %+v", info)
	}
	if len(cfg.Certificates) != 1 {
		t.Fatal("missing certificate")
	}
}

func handshake(t *testing.T, serverCfg, clientCfg *tls.Config) (*tls.Conn, error) {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			_ = c.(*tls.Conn).Handshake()
			_, _ = c.Write([]byte("ok"))
			c.Close()
		}
	}()
	conn, err := tls.Dial("tcp", ln.Addr().String(), clientCfg)
	return conn, err
}

func pkiForTest(t *testing.T, certPEM, keyPEM []byte) (*tls.Config, *tls.Config) {
	t.Helper()
	serverCfg, _, err := BuildConfig(certPEM, keyPEM, true)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		t.Fatal("append cert failed")
	}
	clientCfg := &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.X25519MLKEM768}}
	return serverCfg, clientCfg
}

func TestPQHandshakeAndClassicalRejection(t *testing.T) {
	now := time.Now()
	certPEM, keyPEM, err := GeneratePQCert([]string{"localhost", "127.0.0.1"}, 30, now)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg, clientCfg := pkiForTest(t, certPEM, keyPEM)
	conn, err := handshake(t, serverCfg, clientCfg)
	if err != nil {
		t.Fatalf("PQ handshake failed: %v", err)
	}
	st := conn.ConnectionState()
	if st.CurveID != tls.X25519MLKEM768 {
		t.Fatalf("negotiated curve = %v, want X25519MLKEM768", st.CurveID)
	}
	if st.Version != tls.VersionTLS13 {
		t.Fatalf("negotiated version = %x", st.Version)
	}
	if len(st.PeerCertificates) == 0 {
		t.Fatal("missing peer cert")
	}
	pub, ok := st.PeerCertificates[0].PublicKey.(*mldsa.PublicKey)
	if !ok {
		t.Fatalf("peer cert public key type = %T, want *mldsa.PublicKey", st.PeerCertificates[0].PublicKey)
	}
	if pub.Parameters() != mldsa.MLDSA65() {
		t.Fatalf("peer cert params = %v, want ML-DSA-65", pub.Parameters())
	}
	conn.Close()

	// Classical-only client must be rejected when server requires PQ.
	classical, _, _ := BuildConfig(certPEM, keyPEM, true)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	classicalClient := &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.X25519, tls.CurveP256}}
	if c, err := handshake(t, classical, classicalClient); err == nil {
		c.Close()
		t.Fatal("classical-only client should not complete handshake against strict PQ server")
	}

	// Non-PQ fallback config allows classical client but reports a warning.
	fallback, info, err := BuildConfig(certPEM, keyPEM, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Warnings) == 0 {
		t.Fatal("fallback must produce a warning")
	}
	if c, err := handshake(t, fallback, classicalClient); err != nil {
		t.Fatalf("fallback handshake failed: %v", err)
	} else {
		c.Close()
	}
}

func TestPQCertFieldsAndFiles(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath, generated, err := EnsureAutoCert(dir, []string{"gitol.example.com", "127.0.0.1"}, 7, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !generated || certPath == "" || keyPath == "" {
		t.Fatalf("EnsureAutoCert: generated=%v cert=%q key=%q", generated, certPath, keyPath)
	}
	again, _, generated2, err := EnsureAutoCert(dir, []string{"gitol.example.com"}, 7, time.Now())
	if err != nil || generated2 || again != certPath {
		t.Fatalf("second EnsureAutoCert should reuse: path=%q generated=%v err=%v", again, generated2, err)
	}
	certPEM, _ := readFile(certPath)
	keyPEM, _ := readFile(keyPath)
	if fi, _ := statFile(keyPath); fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("key permissions = %v, want 0600", fi.Mode().Perm())
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := leaf.PublicKey.(*mldsa.PublicKey); !ok {
		t.Fatalf("certificate public key = %T", leaf.PublicKey)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "gitol.example.com" {
		t.Errorf("DNSNames = %v", leaf.DNSNames)
	}
	if len(leaf.IPAddresses) != 1 || !leaf.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")) {
		t.Errorf("IPAddresses = %v", leaf.IPAddresses)
	}
	if time.Until(leaf.NotAfter) < 6*24*time.Hour {
		t.Errorf("NotAfter too short: %v", leaf.NotAfter)
	}
	if leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 || len(leaf.ExtKeyUsage) == 0 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Errorf("key usage wrong: %v %v", leaf.KeyUsage, leaf.ExtKeyUsage)
	}
}

func TestBuildConfigRejectsBadInput(t *testing.T) {
	if _, _, err := BuildConfig([]byte("nope"), []byte("nope"), true); err == nil {
		t.Fatal("expected error for bad PEM")
	}
	if _, _, err := GeneratePQCert(nil, 0, time.Now()); err == nil {
		t.Fatal("expected error for zero days")
	}
}
