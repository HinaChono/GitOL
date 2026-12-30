package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/HinaChono/GitOL/internal/server/tlsutil"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func runTLS(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "generate" {
		fmt.Fprintln(stderr, "usage: gitol tls generate [--host NAME_OR_IP]... [--cert PATH] [--key PATH] [--days N] [--force]")
		return 2
	}
	fs := flag.NewFlagSet("tls generate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var hosts stringList
	fs.Var(&hosts, "host", "DNS name or IP SAN (repeatable; default localhost,127.0.0.1)")
	certPath := fs.String("cert", "gitol-tls-cert.pem", "certificate output path (PEM)")
	keyPath := fs.String("key", "gitol-tls-key.pem", "private key output path (PKCS#8 PEM, 0600)")
	days := fs.Int("days", tlsutil.DefaultCertDays, "certificate validity in days")
	force := fs.Bool("force", false, "overwrite existing files")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "gitol tls generate: unexpected arguments\n")
		return 2
	}
	certPEM, keyPEM, err := tlsutil.GeneratePQCert(hosts, *days, time.Now())
	if err != nil {
		fmt.Fprintf(stderr, "gitol tls generate: %v\n", err)
		return 1
	}
	if err := tlsutil.WriteKeyPair(*certPath, *keyPath, certPEM, keyPEM, *force); err != nil {
		fmt.Fprintf(stderr, "gitol tls generate: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Generated self-signed ML-DSA-65 certificate and key:\n  cert: %s\n  key:  %s (0600)\nConfigure server.tls_enabled=true, server.tls_cert and server.tls_key to use them.\n", *certPath, *keyPath)
	return 0
}
