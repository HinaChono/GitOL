// Package cli implements the gitol command line interface.
package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const usageText = `GitOL - cloud-native Git hosting

Usage:
  gitol init [flags]             Initialize config, admin account and data directory
  gitol serve [--config PATH]    Run the GitOL service
  gitol passwd [--config PATH]   Reset admin password offline (stop the service first)
  gitol tls generate [flags]     Generate a self-signed ML-DSA-65 certificate and key
  gitol doctor [--config PATH]   Diagnose Git, config, storage and post-quantum TLS
  gitol version                  Print version information
`

// Run executes the CLI with explicit streams (testable). It returns an exit code.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		// "serve" is the default subcommand.
		args = []string{"serve"}
	}
	switch args[0] {
	case "version", "--version", "-v":
		return runVersion(stdout)
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usageText)
		return 0
	case "init":
		return runInit(args[1:], stdin, stdout, stderr)
	case "passwd":
		return runPasswd(args[1:], stdin, stdout, stderr)
	case "tls":
		return runTLS(args[1:], stdout, stderr)
	case "serve":
		return runServe(args[1:], stdout, stderr)
	case "doctor":
		return runDoctor(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "gitol: unknown command %q\n\n%s", args[0], usageText)
		return 2
	}
}

// defaultConfigPath searches for the instance config at standard locations.
func defaultConfigPath() string {
	candidates := []string{"gitol.toml"}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		candidates = append(candidates, filepath.Join(xdg, "gitol", "config.toml"))
	} else if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".config", "gitol", "config.toml"))
	}
	if appdata := os.Getenv("APPDATA"); appdata != "" {
		candidates = append(candidates, filepath.Join(appdata, "GitOL", "config.toml"))
	}
	for _, c := range candidates {
		//nolint:gosec // candidates are fixed default locations and the user's home config dir.
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return candidates[0]
}

func runVersion(stdout io.Writer) int {
	return runVersionCmd(stdout)
}
