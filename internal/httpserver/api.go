// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/activity"
	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/blockers"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/decisions"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/incoming"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
	"github.com/ostendorf-cloud/windkraft/internal/opinion"
	"github.com/ostendorf-cloud/windkraft/internal/orchestrator"
	"github.com/ostendorf-cloud/windkraft/internal/project"
	"github.com/ostendorf-cloud/windkraft/internal/provideraccounts"
	"github.com/ostendorf-cloud/windkraft/internal/push"
	"github.com/ostendorf-cloud/windkraft/internal/rentals"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin"
	"github.com/ostendorf-cloud/windkraft/internal/runners"
	"github.com/ostendorf-cloud/windkraft/internal/settings"
	"github.com/ostendorf-cloud/windkraft/internal/task"
	"github.com/ostendorf-cloud/windkraft/internal/usagereview"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// The handlers of the domains, under names that do not clash as embedded fields.
type (
	workflowHandlers = workflow.Handlers
	projectHandlers  = project.Handlers
	opinionHandlers  = opinion.Handlers
	runnerHandlers   = runners.Handlers
	hostHandlers     = hosts.Handlers
	rentalHandlers   = rentals.Service
	loginHandlers    = runnerlogin.Handlers
	runHandlers      = runnerhub.Handlers
	activityHandlers = activity.Handlers
	settingsHandlers = settings.Handlers
	taskHandlers     = task.Handlers
	usageHandlers    = usagestore.Handlers
	providerHandlers = provideraccounts.Handlers
	pushHandlers     = push.Service
	notifyHandlers   = notify.Handlers
	blockerHandlers  = blockers.Handlers
	incomingHandlers = incoming.Handlers
	decisionHandlers = decisions.Handlers

	orchestratorHandlers = orchestrator.Handlers
	usageReviewHandlers  = usagereview.Handlers
)

// Server holds the dependencies shared by the authentication and instance handlers.
type Server struct {
	Auth          *auth.Service
	Instance      config.Instance
	ServerVersion string
}

// API implements the generated contract through the domain handlers and Server.
type API struct {
	pool *pgxpool.Pool
	*workflowHandlers
	*projectHandlers
	*opinionHandlers
	*runnerHandlers
	*hostHandlers
	*rentalHandlers
	*loginHandlers
	*runHandlers
	*activityHandlers
	*settingsHandlers
	*taskHandlers
	*usageHandlers
	*providerHandlers
	*pushHandlers
	*notifyHandlers
	*blockerHandlers
	*incomingHandlers
	*decisionHandlers
	*orchestratorHandlers
	*usageReviewHandlers
	Server
	gate   *orchestrator.Gate
	engine *engine.Service
	logger *slog.Logger

	// enrollLimit counts the failed enrollments of an address, with the failed runner sign-ins.
	enrollLimit    *auth.Limiter
	clientIPHeader string
	// usageRetention is how long the history of the tasks is kept.
	usageRetention time.Duration
}

var _ gen.StrictServerInterface = (*API)(nil)

// NewAPI builds the handlers of every domain on a database pool.
//
// The session and run operations need the recording store and the stop
// function of the engine. Without them they answer 501 where they need them:
// pass WithRunHandlers.
func NewAPI(pool *pgxpool.Pool, authService *auth.Service, logger *slog.Logger, svc *engine.Service, opts ...APIOption) (*API, error) {
	workflows, err := workflow.NewHandlers(pool, logger, svc.Bus(), svc.WorkflowReplaced, svc.Release())
	if err != nil {
		return nil, fmt.Errorf("build workflow handlers: %w", err)
	}
	api := &API{
		pool:             pool,
		engine:           svc,
		logger:           logger,
		runHandlers:      runnerhub.NewHandlers(runnerhub.HandlerOptions{Pool: pool}),
		workflowHandlers: workflows,
		opinionHandlers:  opinion.NewHandlers(pool, svc),
		projectHandlers:  project.NewHandlers(pool, logger, svc.Bus(), svc.ProjectSwitched),
		runnerHandlers:   runners.NewHandlers(pool, svc.Bus(), svc.Now),
		hostHandlers:     hosts.NewHandlers(pool, svc.Bus(), logger, nil),
		loginHandlers:    runnerlogin.NewHandlers(pool, nil),
		activityHandlers: activity.NewHandlers(activity.New(pool, config.DefaultUsageRetention), nil),
		settingsHandlers: settings.NewHandlers(pool),
		decisionHandlers: decisions.NewHandlers(pool),
		taskHandlers:     task.NewHandlers(svc),
		usageHandlers:    usagestore.NewHandlers(usagestore.New(pool), nil),
		providerHandlers: provideraccounts.NewHandlers(pool, svc.Bus(), nil),
		pushHandlers:     push.New(push.Options{Pool: pool, Logger: logger}),
		notifyHandlers:   notify.NewHandlers(pool),
		blockerHandlers:  blockers.NewHandlers(pool),
		incomingHandlers: incoming.NewHandlers(pool, incoming.New(incoming.Options{Engine: svc, Logger: logger})),
		Server:           Server{Auth: authService},
		usageRetention:   config.DefaultUsageRetention,

		usageReviewHandlers: usagereview.NewHandlers(pool, svc, nil),
	}
	// The gate reads runs and budgets through the API, so it follows the options.
	api.gate = orchestrator.NewGate(svc, workflows, api.projectHandlers, api.runnerHandlers, api, api, logger)
	api.orchestratorHandlers = orchestrator.NewHandlers(api.gate)
	// The gate knows what the turns of the built-in orchestrator read and write.
	svc.SetTurns(api.gate)
	api.SetDefaultBranch(svc.LiftMergeHold, svc.BranchChanged)
	api.SetProposals(api.gate)
	api.runnerHandlers.SetDeleter(svc)
	api.hostHandlers.SetDeleter(svc)
	api.SetLoginStore(api.loginHandlers)
	api.rentalHandlers = rentals.New(rentals.Options{Pool: pool, Engine: svc, Hosts: api.hostHandlers, Logger: logger})
	for _, o := range opts {
		o(api)
	}
	// The engine computes the numbers of a review through the report and the statistics.
	svc.SetUsageInput(usagereview.NewInput(pool, api.usageRetention))
	return api, nil
}

// Orchestrator returns the gate of the orchestrator, for the router.
func (a *API) Orchestrator() *orchestrator.Gate { return a.gate }

// APIOption changes the API NewAPI builds.
type APIOption func(*API)

// WithServerVersion supplies the running binary version to authenticated users.
func WithServerVersion(version string) APIOption {
	return func(a *API) { a.ServerVersion = version }
}

// WithInstance gives the API the label of this installation.
func WithInstance(in config.Instance) APIOption {
	return func(a *API) { a.Instance = in }
}

// WithClock sets the clock that tells today and this month for usage, budgets
// and provider accounts. Without it they read the system clock.
func WithClock(now func() time.Time) APIOption {
	return func(a *API) {
		a.usageHandlers.SetClock(now)
		a.providerHandlers.SetClock(now)
	}
}

// WithRunnerHub gives the runner handlers the hub: it tells which runners are
// connected and ends the connection of a runner whose token was rotated. A hub
// that checks sign-ins serves the provider accounts too.
func WithRunnerHub(h runners.Hub) APIOption {
	return func(a *API) {
		a.runnerHandlers.SetHub(h)
		if c, ok := h.(provideraccounts.RunnerHub); ok {
			a.SetRunnerHub(c)
		}
	}
}

// WithHostsKey turns the hosts feature on with the master key that
// encrypts the stored login. Without it every host
// operation and every operation on the stored login answers 409.
func WithHostsKey(key []byte) APIOption {
	return func(a *API) {
		a.hostHandlers.SetMasterKey(key)
		a.loginHandlers.SetMasterKey(key)
	}
}

// WithRentals turns the rentals on with the token of their Hetzner project. Without it every
// operation on a rental except reading answers 409. A test replaces the address and the client.
func WithRentals(token config.Secret, endpoint string, client *http.Client) APIOption {
	return func(a *API) {
		a.rentalHandlers = rentals.New(rentals.Options{
			Pool: a.pool, Engine: a.engine, Hosts: a.hostHandlers, Token: token, Endpoint: endpoint, HTTPClient: client, Logger: a.logger,
		})
	}
}

// Rentals returns the service of the rentals, so the wiring can run its worker.
func (a *API) Rentals() *rentals.Service { return a.rentalHandlers }

// WithEnrollLimit counts a failed exchange of the token of a command against the limiter.
func WithEnrollLimit(l *auth.Limiter, ipHeader string) APIOption {
	return func(a *API) { a.enrollLimit, a.clientIPHeader = l, ipHeader }
}

// Hosts returns the host handlers, so the wiring can recover and close them.
func (a *API) Hosts() *hosts.Handlers { return a.hostHandlers }

// RunnerLogin returns the handlers of the stored login, so the wiring can say who hears of a change.
func (a *API) RunnerLogin() *runnerlogin.Handlers { return a.loginHandlers }

// WithUsageRetention sets how long the history the reports read is kept.
func WithUsageRetention(d time.Duration) APIOption {
	return func(a *API) {
		a.activityHandlers = activity.NewHandlers(activity.New(a.pool, d), nil)
		a.usageRetention = d
	}
}

// WithPush replaces the push handlers, which are off by default, with a
// service that has the VAPID keys.
func WithPush(s *push.Service) APIOption {
	return func(a *API) { a.pushHandlers = s }
}

// WithTagCheck turns the comparison of releases with the Git tags on. wake
// starts a check that was asked for.
func WithTagCheck(wake func()) APIOption {
	return func(a *API) { a.SetTagCheck(wake) }
}

// WithRunHandlers replaces the handlers of sessions and runs, which the wiring
// builds with the recording store and the engine.
func WithRunHandlers(h *runnerhub.Handlers) APIOption {
	return func(a *API) { a.runHandlers = h }
}

// WithIncoming replaces the handlers of sources and incoming items, which have
// no kind on by default, with those of a service that has its adapters.
func WithIncoming(svc *incoming.Service, pool *pgxpool.Pool) APIOption {
	return func(a *API) { a.incomingHandlers = incoming.NewHandlers(pool, svc) }
}
