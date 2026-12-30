package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/instance"
	"github.com/HinaChono/GitOL/internal/server/auth"
)

func runPasswd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("passwd", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "path to config file")
	passwordStdin := fs.Bool("password-stdin", false, "read new password from stdin")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "gitol passwd: unexpected arguments\n")
		return 2
	}
	if *configPath == "" {
		*configPath = defaultConfigPath()
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(stderr, "gitol passwd: %v\n", err)
		return 1
	}
	paths := instance.NewPaths(cfg.DataDirPath(*configPath))
	if err := instance.EnsureDirs(paths); err != nil {
		fmt.Fprintf(stderr, "gitol passwd: %v\n", err)
		return 1
	}
	release, err := instance.Acquire(paths)
	if err != nil {
		if errors.Is(err, instance.ErrAlreadyRunning) {
			fmt.Fprintln(stderr, "gitol passwd: the GitOL service appears to be running; stop it before resetting the password")
		} else {
			fmt.Fprintf(stderr, "gitol passwd: %v\n", err)
		}
		return 1
	}
	defer release()
	pw, err := promptNewPassword(stdin, stdout, stderr, true, *passwordStdin)
	if err != nil {
		fmt.Fprintf(stderr, "gitol passwd: %v\n", err)
		return 1
	}
	store, err := auth.OpenStore(paths.AuthFile, time.Now)
	if err != nil {
		fmt.Fprintf(stderr, "gitol passwd: %v (run gitol init first)\n", err)
		return 1
	}
	if err := store.ResetOffline(pw); err != nil {
		fmt.Fprintf(stderr, "gitol passwd: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "Admin password updated and all personal access tokens revoked. Start GitOL and log in with the new password.")
	_ = os.Stdout
	return 0
}
