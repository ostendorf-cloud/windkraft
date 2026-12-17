// SPDX-License-Identifier: Elastic-2.0

// Command static is the file server of the windkraft web app: `serve`,
// `healthcheck` and `version`.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/ostendorf-cloud/windkraft/internal/static"
)

// Set by the linker: -X main.version=... -X main.revision=...
var (
	version  = "dev"
	revision = "unknown"
)

const usage = "usage: static <serve|healthcheck|version>"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	command := args[0]
	switch command {
	case "serve", "healthcheck", "version":
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}

	if command == "version" {
		fmt.Printf("windkraft app %s (%s)\n", version, revision)
		return 0
	}

	// The first signal starts a clean shutdown. After it the default action is
	// back, so a second signal ends the process at once.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := execute(ctx, command); err != nil {
		logger.ErrorContext(ctx, "command failed", "command", command, "error", err)
		return 1
	}
	return 0
}

func execute(ctx context.Context, command string) error {
	if command == "healthcheck" {
		addr, err := static.LoadListenAddr(os.LookupEnv)
		if err != nil {
			return fmt.Errorf("load settings: %w", err)
		}
		return static.Healthcheck(ctx, addr)
	}

	cfg, err := static.Load(os.LookupEnv)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	logger.InfoContext(ctx, "starting", "version", version, "revision", revision, "dir", cfg.Dir, "api_url", cfg.APIURL)

	root, err := os.OpenRoot(cfg.Dir)
	if err != nil {
		return fmt.Errorf("open the app directory: %w", err)
	}
	defer func() { _ = root.Close() }()

	app, err := static.NewApp(root.FS(), cfg)
	if err != nil {
		return fmt.Errorf("prepare the app: %w", err)
	}
	srv := static.NewServer(cfg.ListenAddr, static.Handler(app, cfg, logger))

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
	}
	return static.Run(ctx, logger, srv, ln)
}
