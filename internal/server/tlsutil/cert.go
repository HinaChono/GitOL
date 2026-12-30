// Package tlsutil implements GitOL's post-quantum TLS configuration and
// self-signed ML-DSA-65 certificate generation using the Go standard library.
package tlsutil

import (
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const DefaultCertDays = 365

// GeneratePQCert creates a self-signed ML-DSA-65 certificate and its PKCS#8
// private key, both PEM encoded. hosts may be DNS names or IP addresses;
// when empty, localhost and 127.0.0.1 are used.
func GeneratePQCert(hosts []string, days int, now time.Time) (certPEM, keyPEM []byte, err error) {
	if days <= 0 || days > 3650 {
		return nil, nil, errors.New("certificate validity days must be between 1 and 3650")
	}
	if now.IsZero() {
		now = time.Now()
	}
	if len(hosts) == 0 {
		hosts = []string{"localhost", "127.0.0.1"}
	}
	priv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, nil, fmt.Errorf("generate ML-DSA-65 key: %w", err)
	}
	seen := map[string]bool{}
	var dns []string
	var ips []net.IP
	for _, h := range hosts {
		h = strings.TrimSpace(h)
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
			ips = append(ips, ip)
		} else {
			dns = append(dns, h)
		}
	}
	if len(dns) == 0 && len(ips) == 0 {
		dns = []string{"localhost"}
		ips = []net.IP{net.IPv4(127, 0, 0, 1)}
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, err
	}
	if serial.Sign() == 0 {
		serial = big.NewInt(1)
	}
	cn := "GitOL Self-Signed ML-DSA-65"
	if len(dns) > 0 {
		cn = dns[0]
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"GitOL"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Duration(days) * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		DNSNames:              dns,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, priv.Public(), priv)
	if err != nil {
		return nil, nil, fmt.Errorf("create certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal private key: %w", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

// WriteKeyPair writes certificate and key files atomically. Existing files
// are only overwritten when force is true.
func WriteKeyPair(certPath, keyPath string, certPEM, keyPEM []byte, force bool) error {
	if !force {
		if _, err := os.Stat(certPath); err == nil {
			return fmt.Errorf("certificate file %s already exists (use --force to overwrite)", certPath)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, err := os.Stat(keyPath); err == nil {
			return fmt.Errorf("key file %s already exists (use --force to overwrite)", keyPath)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := writeAtomic(certPath, certPEM, 0o644, force); err != nil {
		return err
	}
	if err := writeAtomic(keyPath, keyPEM, 0o600, force); err != nil {
		return err
	}
	return nil
}

func writeAtomic(path string, data []byte, perm os.FileMode, force bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if !force {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			return err
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			os.Remove(path)
			return err
		}
		return f.Close()
	}
	tmp, err := os.CreateTemp(dir, ".gitol-tls-*")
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

// EnsureAutoCert creates a self-signed ML-DSA-65 keypair under
// <dataDir>/tls/{cert,key}.pem if it does not exist and returns the paths.
func EnsureAutoCert(dataDir string, hosts []string, days int, now time.Time) (certPath, keyPath string, generated bool, err error) {
	dir := filepath.Join(dataDir, "tls")
	certPath = filepath.Join(dir, "cert.pem")
	keyPath = filepath.Join(dir, "key.pem")
	_, certErr := os.Stat(certPath)
	_, keyErr := os.Stat(keyPath)
	if certErr == nil && keyErr == nil {
		return certPath, keyPath, false, nil
	}
	if certErr == nil || keyErr == nil {
		return "", "", false, fmt.Errorf("incomplete automatic TLS material in %s (both cert.pem and key.pem must exist)", dir)
	}
	if !errors.Is(certErr, os.ErrNotExist) {
		return "", "", false, certErr
	}
	if !errors.Is(keyErr, os.ErrNotExist) {
		return "", "", false, keyErr
	}
	if days <= 0 {
		days = DefaultCertDays
	}
	certPEM, keyPEM, err := GeneratePQCert(hosts, days, now)
	if err != nil {
		return "", "", false, err
	}
	if err := EnsureAutoCertWrite(certPath, keyPath, certPEM, keyPEM); err != nil {
		return "", "", false, err
	}
	return certPath, keyPath, true, nil
}

// EnsureAutoCertWrite writes generated auto-cert files directly (only used by
// EnsureAutoCert after confirming neither file exists).
func EnsureAutoCertWrite(certPath, keyPath string, certPEM, keyPEM []byte) error {
	if err := writeAtomic(certPath, certPEM, 0o644, false); err != nil {
		return err
	}
	if err := writeAtomic(keyPath, keyPEM, 0o600, false); err != nil {
		return err
	}
	return nil
}
