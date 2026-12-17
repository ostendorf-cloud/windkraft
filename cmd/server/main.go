// SPDX-License-Identifier: Elastic-2.0

// Command server is the windkraft server: `serve`, `migrate` and `healthcheck`.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

const usage = "usage: server <serve|migrate|healthcheck>"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		logger.ErrorContext(ctx, "load configuration", "error", err)
		return 1
	}
	logger = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))

	switch args[0] {
	case "serve":
		err = serve(ctx, logger, cfg)
	case "migrate":
		err = db.Migrate(ctx, cfg.DatabaseURL.Reveal(), logger)
	case "healthcheck":
		err = httpserver.Healthcheck(ctx, cfg.ListenAddr)
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	if err != nil {
		logger.ErrorContext(ctx, "command failed", "command", args[0], "error", err)
		return 1
	}
	return 0
}

func serve(ctx context.Context, logger *slog.Logger, cfg config.Config) error {
	if err := cfg.ValidateServe(); err != nil {
		return err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL.Reveal())
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()

	metrics := httpserver.NewMetrics()
	handler := httpserver.New(httpserver.Options{
		Logger:         logger,
		Metrics:        metrics,
		Database:       pool,
		AllowedOrigins: cfg.AllowedOrigins,
		AllowedHosts:   cfg.AllowedHosts,
	})

	err = httpserver.Run(ctx, logger, httpserver.ShutdownTimeout,
		httpserver.NewServer(cfg.ListenAddr, handler),
		httpserver.NewMetricsServer(cfg.MetricsAddr, metrics),
	)
	if err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("run servers: %w", err)
	}
	return nil
}
