// SPDX-License-Identifier: Elastic-2.0

// Command server is the windkraft server: `serve`, `migrate`, `healthcheck`
// and `version`.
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

	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/push"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Set by the linker: -X main.version=... -X main.revision=...
var (
	version  = "dev"
	revision = "unknown"
)

// cleanupInterval is how often expired sessions and sign-ins are deleted.
const cleanupInterval = 10 * time.Minute

const usage = "usage: server <serve|migrate|healthcheck|version>"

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
	case "serve", "migrate", "healthcheck", "version":
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}

	if command == "version" {
		fmt.Printf("windkraft %s (%s)\n", version, revision)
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
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	logger.InfoContext(ctx, "starting", "command", command, "version", version, "revision", revision)

	if command == "migrate" {
		return db.Migrate(ctx, cfg.DatabaseURL.Reveal(), logger)
	}
	return serve(ctx, logger, cfg)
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

	authService, err := auth.New(auth.Options{Config: cfg.Auth, Origin: cfg.AllowedOrigins[0], DB: pool, Logger: logger})
	if err != nil {
		return fmt.Errorf("build the sign-in: %w", err)
	}
	if err := workflow.EnsureDefaults(ctx, pool, logger); err != nil {
		return fmt.Errorf("create the defaults: %w", err)
	}
	bus := events.NewMemory()
	// The runner hub joins the engine in a later step: Hub stays nil here.
	pushService := push.New(push.Options{
		Pool: pool, PublicKey: cfg.VAPID.PublicKey, PrivateKey: cfg.VAPID.PrivateKey.Reveal(), Subject: cfg.VAPID.Subject, Logger: logger,
	})
	engineService := engine.NewService(engine.Options{Pool: pool, Bus: bus, Notify: pushService, Logger: logger})
	resources, err := httpserver.NewAPI(pool, authService, logger, engineService, httpserver.WithPush(pushService))
	if err != nil {
		return fmt.Errorf("build the API: %w", err)
	}

	metrics := httpserver.NewMetrics()
	lifecycle := httpserver.NewLifecycle()
	handler, err := httpserver.New(httpserver.Options{
		Logger:         logger,
		Metrics:        metrics,
		Database:       pool,
		AllowedOrigins: cfg.AllowedOrigins,
		AllowedHosts:   cfg.AllowedHosts,
		Lifecycle:      lifecycle,
		API:            resources,
		Events:         bus,
		Sessions:       authService,
		ClientIPHeader: cfg.Auth.ClientIPHeader,
	})
	if err != nil {
		return fmt.Errorf("build the handler: %w", err)
	}

	api, err := httpserver.Listen(ctx, httpserver.NewServer(cfg.ListenAddr, handler))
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

	// The scheduler stops before the pool closes.
	schedCtx, stopScheduler := context.WithCancel(ctx)
	schedulerDone := make(chan struct{})
	go func() {
		defer close(schedulerDone)
		engineService.RunScheduler(schedCtx, engine.DefaultTick)
	}()
	err = httpserver.Run(ctx, logger, httpserver.ShutdownTimeout, cfg.ShutdownDrainDelay, lifecycle, api, metricsServer)
	stopScheduler()
	<-schedulerDone
	if err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("run servers: %w", err)
	}
	return nil
}
