package tlsutil

import (
	"crypto/mldsa"
	"crypto/tls"
	"crypto/x509"
	"fmt"
)

// Info describes the active TLS configuration and post-quantum status.
type Info struct {
	CertKeyAlgorithm string   `json:"cert_key_algorithm"`
	IsPQCert         bool     `json:"is_pq_cert"`
	RequirePQ        bool     `json:"require_pq"`
	MinTLSVersion    string   `json:"min_tls_version"`
	Curves           []string `json:"curves"`
	Warnings         []string `json:"warnings,omitempty"`
}

// BuildConfig creates a TLS 1.3-only server config. When requirePQ is true,
// only the hybrid post-quantum group X25519MLKEM768 is allowed.
func BuildConfig(certPEM, keyPEM []byte, requirePQ bool) (*tls.Config, Info, error) {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, Info{}, fmt.Errorf("load TLS keypair: %w", err)
	}
	if len(pair.Certificate) == 0 {
		return nil, Info{}, fmt.Errorf("TLS keypair has no certificates")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, Info{}, fmt.Errorf("parse leaf certificate: %w", err)
	}
	pair.Leaf = leaf
	info := Info{
		RequirePQ:     requirePQ,
		MinTLSVersion: "TLS 1.3",
		Curves:        []string{},
	}
	switch leaf.PublicKey.(type) {
	case *mldsa.PublicKey:
		info.CertKeyAlgorithm = "ML-DSA-65"
		info.IsPQCert = true
		if pub, ok := leaf.PublicKey.(*mldsa.PublicKey); ok {
			info.CertKeyAlgorithm = "ML-DSA-" + pub.Parameters().String()
		}
	default:
		info.CertKeyAlgorithm = leaf.PublicKeyAlgorithm.String()
	}
	curves := []tls.CurveID{}
	if requirePQ {
		curves = append(curves, tls.X25519MLKEM768)
	} else {
		curves = append(curves, tls.X25519MLKEM768, tls.X25519, tls.CurveP256)
		info.Warnings = append(info.Warnings, "tls_require_pq=false: classical key exchange fallback (X25519/P-256) is enabled; this weakens post-quantum protection")
	}
	if !info.IsPQCert {
		info.Warnings = append(info.Warnings, fmt.Sprintf("certificate key/signature algorithm %s is not post-quantum; hybrid PQ key exchange still protects confidentiality, use an ML-DSA certificate for a fully post-quantum handshake", info.CertKeyAlgorithm))
	}
	for _, c := range curves {
		info.Curves = append(info.Curves, c.String())
	}
	cfg := &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: curves,
		Certificates:     []tls.Certificate{pair},
	}
	return cfg, info, nil
}
