package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/instance"
	"github.com/HinaChono/GitOL/internal/server/auth"
	"golang.org/x/term"
)

func readPasswordLine(stdin io.Reader) (string, error) {
	br := bufio.NewReader(stdin)
	line, err := br.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", errors.New("no password provided on stdin")
	}
	return line, nil
}

// promptNewPassword reads a new password from stdin (TTY uses hidden prompt,
// non-TTY reads one line if confirm is false or two lines otherwise).
func promptNewPassword(stdin io.Reader, stdout, stderr io.Writer, confirm bool, nonInteractive bool) (string, error) {
	if nonInteractive {
		pw, err := readPasswordLine(stdin)
		if err != nil {
			return "", err
		}
		return pw, nil
	}
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(stdout, "Admin password: ")
		b1, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(stdout)
		if err != nil {
			return "", err
		}
		if !confirm {
			return string(b1), nil
		}
		fmt.Fprint(stdout, "Confirm password: ")
		b2, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(stdout)
		if err != nil {
			return "", err
		}
		if string(b1) != string(b2) {
			return "", errors.New("passwords do not match")
		}
		return string(b1), nil
	}
	br := bufio.NewReader(stdin)
	readLine := func() (string, error) {
		line, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(stdout, "Admin password: ")
	p1, err := readLine()
	if err != nil {
		return "", err
	}
	if !confirm {
		if p1 == "" {
			return "", errors.New("no password provided on stdin")
		}
		return p1, nil
	}
	fmt.Fprint(stdout, "Confirm password: ")
	p2, err := readLine()
	if err != nil {
		return "", err
	}
	if p1 != p2 {
		return "", errors.New("passwords do not match")
	}
	if p1 == "" {
		return "", errors.New("no password provided on stdin")
	}
	return p1, nil
}

func runInit(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "path to write config (default ./gitol.toml)")
	dataDir := fs.String("data-dir", "", "local data directory (default ./data)")
	owner := fs.String("owner", "", "default owner slug (default gitol)")
	bind := fs.String("bind", "", "listen address (default 127.0.0.1:7280)")
	publicURL := fs.String("public-url", "", "public origin URL, no path prefix")
	passwordStdin := fs.Bool("password-stdin", false, "read admin password from stdin")
	force := fs.Bool("force", false, "overwrite existing config/auth")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "gitol init: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if *configPath == "" {
		*configPath = "gitol.toml"
	}
	cfg := config.Default()
	if *dataDir != "" {
		cfg.Server.DataDir = *dataDir
	}
	if *owner != "" {
		cfg.Server.DefaultOwner = *owner
	}
	if *bind != "" {
		cfg.Server.Bind = *bind
	}
	if *publicURL != "" {
		cfg.Server.PublicURL = strings.TrimRight(*publicURL, "/")
	}
	absConfig, err := filepath.Abs(*configPath)
	if err != nil {
		fmt.Fprintf(stderr, "gitol init: %v\n", err)
		return 1
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "gitol init: invalid config: %v\n", err)
		return 1
	}
	if _, err := os.Stat(absConfig); err == nil && !*force {
		fmt.Fprintf(stderr, "gitol init: config %s already exists (use --force to overwrite)\n", absConfig)
		return 1
	}
	paths := instance.NewPaths(cfg.DataDirPath(absConfig))
	if _, err := os.Stat(paths.AuthFile); err == nil && !*force {
		fmt.Fprintf(stderr, "gitol init: %s already exists (use --force to overwrite)\n", paths.AuthFile)
		return 1
	}
	password := os.Getenv("GITOL_ADMIN_PASSWORD")
	nonInteractive := *passwordStdin
	if password == "" {
		pw, err := promptNewPassword(stdin, stdout, stderr, true, nonInteractive)
		if err != nil {
			fmt.Fprintf(stderr, "gitol init: %v\n", err)
			return 1
		}
		password = pw
	}
	if err := auth.ValidatePassword(password); err != nil {
		fmt.Fprintf(stderr, "gitol init: %v\n", err)
		return 1
	}
	if err := config.SaveNew(absConfig, cfg); err != nil {
		fmt.Fprintf(stderr, "gitol init: write config: %v\n", err)
		return 1
	}
	if err := instance.EnsureDirs(paths); err != nil {
		fmt.Fprintf(stderr, "gitol init: %v\n", err)
		return 1
	}
	if _, err := instance.LoadOrCreateInstanceID(paths); err != nil {
		fmt.Fprintf(stderr, "gitol init: %v\n", err)
		return 1
	}
	if _, err := auth.InitStore(paths.AuthFile, password, time.Now); err != nil {
		fmt.Fprintf(stderr, "gitol init: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Initialized GitOL:\n  config: %s\n  data:   %s\n\nNext steps:\n  1. Add a WebDAV or S3 storage in %s (or via the WebUI)\n  2. Run: gitol serve --config %s\n  3. Open: %s/ui/\n", absConfig, paths.DataDir, absConfig, absConfig, cfg.Server.PublicURL)
	return 0
}
