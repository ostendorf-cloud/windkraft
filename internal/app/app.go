// SPDX-License-Identifier: Elastic-2.0

// Package app builds the server: the engine, the runner hub, the recording
// store, web push and the router, wired together. The server command and the
// end-to-end test build it the same way.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/alert"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/branchwatch"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/githubapp"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/incoming"
	domainmetrics "github.com/ostendorf-cloud/windkraft/internal/metrics"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
	"github.com/ostendorf-cloud/windkraft/internal/orchestrator"
	"github.com/ostendorf-cloud/windkraft/internal/push"
	"github.com/ostendorf-cloud/windkraft/internal/rentals"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
	"github.com/ostendorf-cloud/windkraft/internal/tagcheck"
)

// RetentionInterval is how often the job deletes expired recordings.
const RetentionInterval = time.Hour

// Options are the inputs of the server.
type Options struct {
	Config config.Config
	Pool   *pgxpool.Pool
	Logger *slog.Logger
	// Auth serves the login routes. Tests that do not sign in leave it nil.
	Auth *auth.Service
	// Sessions authenticates the session cookie. The default is Auth.
	Sessions httpserver.SessionAuthenticator
	// Lifecycle is shared with httpserver.Run. The default is a new one.
	Lifecycle *httpserver.Lifecycle
	Metrics   *httpserver.Metrics
	// Version is the release version of the server. The setup of a host installs the runner of this release.
	Version string
	// Now is the clock of the engine. The default is the wall clock.
	Now func() time.Time
	// Tick is the interval of the scheduler. The default is engine.DefaultTick.
	Tick time.Duration
	// Hub options a test may set: heartbeat timing and the clock of the hub.
	HubClock          runnerhub.Clock
	HeartbeatInterval time.Duration
	HeartbeatTimeout  time.Duration
	// WebhookClient calls the webhooks of users. The default reaches public
	// addresses only; a test sets one that reaches its receiver.
	WebhookClient *http.Client
	// HetznerEndpoint and HetznerClient replace the API of Hetzner in a test.
	HetznerEndpoint string
	HetznerClient   *http.Client
}

// App is the built server.
type App struct {
	Handler   http.Handler
	Lifecycle *httpserver.Lifecycle
	Engine    *engine.Service
	Hub       *runnerhub.Hub
	Store     *runnerhub.Store
	Bus       events.Bus
	notify    *notify.Service
	alert     *alert.Sender
	hosts     *hosts.Handlers
	rentals   *rentals.Service
	incoming  *incoming.Service
	// branches watches the default branches. Nil without a GitHub App.
	branches *branchwatch.Watcher
	// tags compares releases with the Git tags. Nil without a GitHub App.
	tags *tagcheck.Checker

	tick   time.Duration
	logger *slog.Logger
	cfg    config.Config

	mu      sync.Mutex
	cancel  context.CancelFunc
	running sync.WaitGroup
}

// New builds the server. It opens the recording store under the data
// directory. Call Start to run the scheduler and the retention job, and Close
// when the server has stopped.
func New(o Options) (*App, error) {
	cfg := o.Config
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	o.Logger = httpserver.RequestLogger(o.Logger)
	if cfg.Recordings.DataDir == "" {
		return nil, errors.New("app: the data directory is required")
	}
	store, err := runnerhub.OpenStore(cfg.Recordings.DataDir)
	if err != nil {
		return nil, fmt.Errorf("open the recording store: %w", err)
	}
	lifecycle := o.Lifecycle
	if lifecycle == nil {
		lifecycle = httpserver.NewLifecycle()
	}
	bus := events.NewMemory()
	pushService := push.New(push.Options{
		Pool: o.Pool, PublicKey: cfg.VAPID.PublicKey, PrivateKey: cfg.VAPID.PrivateKey.Reveal(), Subject: cfg.VAPID.Subject, Logger: o.Logger,
	})
	channels := map[string]notify.Channel{notify.ChannelWebhook: notify.NewWebhook(o.Pool, o.WebhookClient, o.Logger)}
	if pushService.Enabled() {
		channels[notify.ChannelPush] = pushService
	}
	notifier := notify.New(notify.Options{Pool: o.Pool, Channels: channels, Logger: o.Logger})
	// The hub needs the reports of the engine and the engine needs the hub:
	// the engine is built first and gets the hub right after.
	metrics := o.Metrics
	if metrics == nil {
		metrics = httpserver.NewMetrics()
	}
	domain := domainmetrics.NewDomain(o.Logger)
	alertSender := alert.New(alert.Options{
		URL: cfg.Alert.WebhookURL.Reveal(), Secret: cfg.Alert.WebhookSecret.Reveal(), Logger: o.Logger,
	})
	// Without a webhook the engine gets no alerter, so the scheduler skips the alarm queries.
	var alerter engine.Alerter
	if alertSender.Enabled() {
		alerter = alertSender
	}
	// The first origin counts, as for the sign-in. Only serve requires one.
	var appURL string
	if len(cfg.AllowedOrigins) > 0 {
		appURL = cfg.AllowedOrigins[0] + cfg.Auth.WebPath
	}
	engineService := engine.NewService(engine.Options{
		Release: o.Version, AppURL: appURL, Pool: o.Pool, Bus: bus, Notify: notifier, Observe: domain, Alert: alerter,
		AlertWaitThreshold: cfg.Alert.WaitThreshold, ResumeSessions: cfg.ResumeSessions, Logger: o.Logger, Now: o.Now, Standing: orchestrator.ReadStanding,
	})
	hub, err := runnerhub.New(runnerhub.Options{
		Pool: o.Pool, Reports: engineService.Reports(), Store: store, Bus: bus, Logger: o.Logger, Clock: o.HubClock,
		HeartbeatInterval: o.HeartbeatInterval, HeartbeatTimeout: o.HeartbeatTimeout,
		Retention: cfg.Recordings.Retention, UsageRetention: cfg.Usage.Retention, ClientIPHeader: cfg.Auth.ClientIPHeader, Shutdown: lifecycle.Done(),
	})
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("build the runner hub: %w", err)
	}
	engineService.SetHub(hub)
	domain.Register(metrics.Registry(), o.Pool, hub.Connected)

	runHandlers := runnerhub.NewHandlers(runnerhub.HandlerOptions{
		Pool: o.Pool, Store: store, Stopper: engineService, AllowedOrigins: cfg.AllowedOrigins, Shutdown: lifecycle.Done(),
	})
	incomingMetrics := domainmetrics.NewIncoming()
	incomingMetrics.Register(metrics.Registry())
	incomingService, err := newIncoming(cfg, engineService, o, incomingMetrics)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	// One client serves the watch of the default branches and the tag checks, so
	// both know the API limit.
	var (
		client *githubapp.Client
		tags   *tagcheck.Checker
		app    []httpserver.APIOption
	)
	if cfg.GitHubChecksApp.Enabled() {
		key, err := cfg.GitHubChecksApp.Key()
		if err != nil {
			_ = store.Close()
			return nil, fmt.Errorf("the private key of the GitHub App %w", err)
		}
		client = githubapp.New(githubapp.Options{AppID: cfg.GitHubChecksApp.ID, Key: key, APIURL: cfg.GitHubChecksApp.APIURL})
		tags = tagcheck.New(tagcheck.Options{Pool: o.Pool, GitHub: client, Bus: bus, Logger: o.Logger})
		app = append(app, httpserver.WithTagCheck(tags.Wake))
	}
	resources, err := httpserver.NewAPI(o.Pool, o.Auth, o.Logger, engineService, append(app,
		httpserver.WithServerVersion(o.Version),
		httpserver.WithPush(pushService), httpserver.WithRunHandlers(runHandlers), httpserver.WithRunnerHub(hub), httpserver.WithHostsKey(cfg.Hosts.Key()),
		httpserver.WithRentals(cfg.Hetzner.Token, o.HetznerEndpoint, o.HetznerClient), httpserver.WithInstance(cfg.Instance),
		httpserver.WithUsageRetention(cfg.Usage.Retention),
		httpserver.WithIncoming(incomingService, o.Pool),
		httpserver.WithEnrollLimit(hub.FailedAuth(), cfg.Auth.ClientIPHeader))...)
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("build the API: %w", err)
	}
	setupSteps, err := setup.New(setup.Options{Version: o.Version, ServerURL: cfg.Auth.PublicURL, Registrar: resources.Hosts().Registrar()})
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("build the host setup: %w", err)
	}
	resources.Hosts().SetSetup(setupSteps)
	resources.Hosts().SetHub(hub)
	resources.Hosts().SetCommand(o.Version, cfg.Auth.PublicURL)
	hub.SetHosts(resources.Hosts())
	// A change of the stored login goes to the hosts that hold one.
	resources.RunnerLogin().SetListener(resources.Hosts())
	sessions := o.Sessions
	if sessions == nil {
		if o.Auth == nil {
			_ = store.Close()
			return nil, errors.New("app: Auth or Sessions is required")
		}
		sessions = o.Auth
	}
	// A token is checked by the sign-in service only: a test that replaces the
	// sessions has no tokens.
	var tokens httpserver.TokenAuthenticator
	var reporters httpserver.UsageReporterAuthenticator
	if o.Auth != nil {
		tokens, reporters = o.Auth, o.Auth
	}
	if err := metrics.Registry().Register(runnerhub.NewMetricsCollector(hub)); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("register the metrics of the runners: %w", err)
	}
	routes := []httpserver.Route{
		{Pattern: "GET /v1/runner/connect", Handler: hub.ServeConnect()},
		{Pattern: "GET /v1/runs/{run_id}/terminal", Handler: runHandlers.ServeTerminal()},
	}
	var branches *branchwatch.Watcher
	if client != nil {
		interval := branchwatch.PollInterval
		if cfg.GitHubChecksApp.WebhookSecret.Reveal() != "" {
			interval = branchwatch.WebhookInterval
		}
		branches = branchwatch.New(sqlcgen.New(o.Pool), client, engineService, interval, o.Logger)
		engineService.SetMergeListener(branches.Project)
		if secret := cfg.GitHubChecksApp.WebhookSecret.Reveal(); secret != "" {
			routes = append(routes, httpserver.Route{Pattern: httpserver.PatternGitHubChecksWebhook, Handler: httpserver.GitHubChecksWebhook([]byte(secret), cfg.Auth.ClientIPHeader, branches.Repository)})
		}
	}
	handler, err := httpserver.New(httpserver.Options{
		Logger:         o.Logger,
		Metrics:        metrics,
		Database:       o.Pool,
		AllowedOrigins: cfg.AllowedOrigins,
		AllowedHosts:   cfg.AllowedHosts,
		Lifecycle:      lifecycle,
		API:            resources,
		Events:         bus,
		Sessions:       sessions,
		Tokens:         tokens,
		UsageReporters: reporters,
		RunnerAuth:     hub,
		RunReadAuth:    hub,
		Orchestrator:   resources.Orchestrator(),
		ClientIPHeader: cfg.Auth.ClientIPHeader,
		Incoming:       incomingService,
		Routes:         routes,
	})
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("build the handler: %w", err)
	}
	return &App{
		Handler: handler, Lifecycle: lifecycle, Engine: engineService, Hub: hub, Store: store, Bus: bus, notify: notifier, alert: alertSender, hosts: resources.Hosts(), rentals: resources.Rentals(), incoming: incomingService, branches: branches, tags: tags,
		tick: o.Tick, logger: o.Logger, cfg: cfg,
	}, nil
}

// Start runs the scheduler and the retention job until ctx ends or Stop is
// called.
func (a *App) Start(ctx context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		return
	}
	ctx, a.cancel = context.WithCancel(ctx)
	if err := a.Engine.NameIdleBranches(ctx); err != nil {
		a.logger.Error("name idle task branches", slog.Any("error", err))
	}
	// Deliveries that were pending when the server stopped go out now.
	a.notify.Start(ctx)
	// An operation a restart cut off is not running any more.
	if err := a.hosts.Recover(ctx); err != nil {
		a.logger.Error("recover host operations", slog.Any("error", err))
	}
	// Without the App no old hold may stay.
	if a.branches == nil {
		if err := a.Engine.ForgetDefaultBranches(ctx); err != nil {
			a.logger.Error("forget the default branches", slog.Any("error", err))
		}
	} else {
		a.running.Add(1)
		go func() {
			defer a.running.Done()
			a.branches.Run(ctx)
		}()
	}
	if a.tags != nil {
		a.running.Add(1)
		go func() {
			defer a.running.Done()
			a.tags.Run(ctx)
		}()
	}
	a.running.Add(4)
	go func() {
		defer a.running.Done()
		a.Engine.RunScheduler(ctx, a.tick)
	}()
	go func() {
		defer a.running.Done()
		a.Hub.RunRetention(ctx, RetentionInterval)
	}()
	go func() {
		defer a.running.Done()
		a.incoming.Run(ctx)
	}()
	go func() {
		defer a.running.Done()
		a.rentals.RunWorker(ctx)
	}()
}

// Stop ends the scheduler and the retention job and waits for them. Call it
// after the servers stopped and before the pool closes.
func (a *App) Stop() {
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.running.Wait()
}

// closeWait is how long Close waits for the connections and the notification worker.
const closeWait = 10 * time.Second

// Close stops the jobs, waits for the runner connections and the notification worker
// to end and closes the recording store. Call it after the servers stopped and
// before the pool closes.
func (a *App) Close(ctx context.Context) error {
	a.Stop()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeWait)
	defer cancel()
	a.Hub.Wait(ctx)
	a.notify.Close(ctx)
	a.alert.Close(ctx)
	a.hosts.Close()
	return a.Store.Close()
}

// newIncoming builds the service of the sources with an adapter for every kind
// that has credentials.
func newIncoming(cfg config.Config, eng *engine.Service, o Options, obs incoming.Observer) (*incoming.Service, error) {
	var adapters []incoming.Adapter
	if g := cfg.Incoming.GitHub; g.Enabled() {
		key, err := g.Key()
		if err != nil {
			return nil, fmt.Errorf("read the private key of the GitHub App: %w", err)
		}
		adapters = append(adapters, incoming.NewGitHub(incoming.GitHubOptions{
			WebhookSecret: g.WebhookSecret.Reveal(), Client: githubapp.New(githubapp.Options{AppID: g.AppID, Key: key, APIURL: g.APIURL, Now: o.Now}),
		}))
	}
	if l := cfg.Incoming.Linear; l.Enabled() {
		adapters = append(adapters, incoming.NewLinear(incoming.LinearOptions{
			APIKey: l.APIKey.Reveal(), WebhookSecret: l.WebhookSecret.Reveal(), APIURL: l.APIURL, Now: o.Now,
			Users: l.Users,
		}))
	}
	return incoming.New(incoming.Options{Engine: eng, Adapters: adapters, Logger: o.Logger, Observer: obs, Now: o.Now, Allowed: cfg.Auth.Allowed}), nil
}
