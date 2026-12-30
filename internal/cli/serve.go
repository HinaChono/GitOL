package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/HinaChono/GitOL/internal/config"
	"github.com/HinaChono/GitOL/internal/instance"
	"github.com/HinaChono/GitOL/internal/server"
	"github.com/HinaChono/GitOL/internal/version"
)

func runServe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "path to config file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "gitol serve: unexpected arguments")
		return 2
	}
	if *configPath == "" {
		*configPath = defaultConfigPath()
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(stderr, "gitol serve: %v\n", err)
		return 1
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	app, err := server.New(server.Options{
		ConfigPath: *configPath, Config: cfg, ConfigStore: &config.Store{Path: *configPath},
		Logger: logger, Version: version.Version,
	})
	if err != nil {
		if errors.Is(err, instance.ErrAlreadyRunning) {
			fmt.Fprintln(stderr, "gitol serve: another GitOL instance is already using this data directory")
		} else {
			fmt.Fprintf(stderr, "gitol serve: %v\n", err)
		}
		return 1
	}
	defer func() { _ = app.Close() }()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(stdout, "GitOL %s starting (config %s, public URL %s)\n", version.Version, *configPath, cfg.Server.PublicURL)
	if err := app.Start(ctx); err != nil {
		fmt.Fprintf(stderr, "gitol serve: %v\n", err)
		return 1
	}
	return 0
}
