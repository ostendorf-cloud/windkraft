// SPDX-License-Identifier: Elastic-2.0

// Command server is the windkraft server: `serve`, `migrate`, `demo-data`,
// `healthcheck` and `version`.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/app"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/dbwait"
	"github.com/ostendorf-cloud/windkraft/internal/demodata"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/telemetry"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Set by the linker: -X main.version=... -X main.revision=...
var (
	version  = "dev"
	revision = "unknown"
)

// cleanupInterval is how often expired sessions and sign-ins are deleted.
const cleanupInterval = 10 * time.Minute

const usage = "usage: server <serve|migrate|demo-data|healthcheck|version|--version>"

// versionLine is what `version` and `--version` print.
func versionLine() string { return fmt.Sprintf("windkraft %s (%s)", version, revision) }

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	command := args[0]
	if command == "--version" {
		command = "version"
	}
	switch command {
	case "serve", "migrate", "demo-data", "healthcheck", "version":
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}

	if command == "version" {
		fmt.Println(versionLine())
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
		addr, err := config.LoadListenAddr(os.LookupEnv)
		if err != nil {
			return err
		}
		return httpserver.Healthcheck(ctx, addr)
	}

	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return err
	}
	logger := httpserver.RequestLogger(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel})))
	logger.InfoContext(ctx, "starting", "command", command, "version", version, "revision", revision)

	if command == "migrate" {
		return db.Migrate(ctx, cfg.DatabaseURL.Reveal(), logger, db.WithWait(dbwait.Default(cfg.DatabaseWait, logger)))
	}
	if command == "demo-data" {
		return loadDemoData(ctx, logger, cfg)
	}
	return serve(ctx, logger, cfg)
}

// loadDemoData migrates the database like `migrate`, creates the default workflows like `serve`
// and fills the empty database with invented data. It refuses before it touches the database
// unless the instance opted in.
func loadDemoData(ctx context.Context, logger *slog.Logger, cfg config.Config) error {
	if err := demodata.Enabled(cfg.DemoData); err != nil {
		return err
	}
	wait := db.WithWait(dbwait.Default(cfg.DatabaseWait, logger))
	if err := db.Migrate(ctx, cfg.DatabaseURL.Reveal(), logger, wait); err != nil {
		return err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL.Reveal(), wait)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()
	if err := workflow.Install(ctx, pool, logger, version); err != nil {
		return fmt.Errorf("create the defaults: %w", err)
	}
	summary, err := demodata.Load(ctx, pool, cfg.DemoData)
	if err != nil {
		return err
	}
	fmt.Println(summary)
	return nil
}

func serve(ctx context.Context, logger *slog.Logger, cfg config.Config) error {
	if err := cfg.ValidateServe(); err != nil {
		return err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL.Reveal(), db.WithWait(dbwait.Default(cfg.DatabaseWait, logger)))
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()

	authService, err := auth.New(auth.Options{Config: cfg.Auth, Origin: cfg.AllowedOrigins[0] + cfg.Auth.WebPath, DB: pool, Logger: logger})
	if err != nil {
		return fmt.Errorf("build the sign-in: %w", err)
	}
	if err := workflow.Install(ctx, pool, logger, version); err != nil {
		return fmt.Errorf("create the defaults: %w", err)
	}
	lifecycle := httpserver.NewLifecycle()
	metrics := httpserver.NewMetrics()
	metrics.Registry().MustRegister(usagestore.NewCollector(pool, logger))
	// The order of the defers matters: stopExport sends the metrics a last time
	// after server.Close and before pool.Close, because the gauges read the database.
	stopExport, err := telemetry.Start(ctx, cfg.OTLPMetrics, metrics.Registry(), logger)
	if err != nil {
		return fmt.Errorf("start the export of the metrics: %w", err)
	}
	defer stopExport(ctx)
	if cfg.OTLPMetrics.Enabled {
		logger.InfoContext(ctx, "the metrics are also sent over OTLP", "target", cfg.OTLPMetrics.Target)
	}
	server, err := app.New(app.Options{
		Config: cfg, Pool: pool, Logger: logger, Auth: authService, Lifecycle: lifecycle, Metrics: metrics, Version: version,
	})
	if err != nil {
		return err
	}
	defer func() {
		if err := server.Close(ctx); err != nil {
			logger.ErrorContext(ctx, "close the server", "error", err)
		}
	}()

	api, err := httpserver.Listen(ctx, httpserver.NewServer(cfg.ListenAddr, server.Handler))
	if err != nil {
		return err
	}
	metricsServer, err := httpserver.Listen(ctx, httpserver.NewMetricsServer(cfg.MetricsAddr, metrics))
	if err != nil {
		_ = api.Listener.Close()
		return err
	}

	// The clean-up of expired sessions runs until the shutdown begins.
	cleanupCtx, stopCleanup := context.WithCancel(ctx)
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		authService.RunCleanup(cleanupCtx, cleanupInterval)
	}()
	defer func() {
		stopCleanup()
		<-cleanupDone
	}()

	// The scheduler and the retention job stop when the shutdown signal comes,
	// and Stop waits for them before the pool closes.
	server.Start(ctx)
	err = httpserver.Run(ctx, logger, httpserver.ShutdownTimeout, cfg.ShutdownDrainDelay, lifecycle, api, metricsServer)
	server.Stop()
	if err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("run servers: %w", err)
	}
	return nil
}
