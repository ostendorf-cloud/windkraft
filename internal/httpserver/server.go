// SPDX-License-Identifier: Elastic-2.0

// Package httpserver builds the HTTP side of the server: the router, the
// middleware, the health endpoints and the metrics.
package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/incoming"
)

const (
	apiBasePath        = "/v1"
	readHeaderTimeout  = 10 * time.Second
	idleTimeout        = 2 * time.Minute
	readyTimeout       = 2 * time.Second
	defaultBodyTimeout = 30 * time.Second
)

// routePattern is the form of a route: a method, a space and an absolute path.
var routePattern = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS) /[^\s]*$`)

// requestValidation is built once per process: parsing the contract is the
// expensive part of New, and the middleware only reads its copy of it.
// Validation changes that copy, so nothing else may use it.
var requestValidation = sync.OnceValues(func() (Middleware, error) {
	spec, err := gen.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("load the embedded contract: %w", err)
	}
	validate, err := validationMiddleware(spec)
	if err != nil {
		return nil, fmt.Errorf("build the request validation: %w", err)
	}
	return validate, nil
})

// Route is a handler mounted by hand under a method and path pattern, for
// example "GET /v1/runner/connect".
type Route struct {
	Pattern string
	Handler http.Handler
}

// Pinger checks that a backing service answers.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Options are the inputs of the router.
type Options struct {
	Logger         *slog.Logger
	Metrics        *Metrics
	Database       Pinger
	AllowedOrigins []string
	AllowedHosts   []string
	// API answers the operations of the contract. The default answers 501
	// for every one.
	API gen.StrictServerInterface
	// NewID makes a request ID. The default is a UUIDv7.
	NewID func() string
	// Lifecycle tells the handlers about the shutdown. The default never ends.
	Lifecycle *Lifecycle
	// Sessions authenticates the session cookie of every route under
	// /v1 except the login routes, the label of the instance and the runner
	// connection. Required.
	Sessions SessionAuthenticator
	// Tokens authenticates the personal API token of a request with an
	// Authorization header. Without it every such request is answered 401.
	Tokens TokenAuthenticator
	// UsageReporters checks the token of a computer that reports usage. Without
	// it a request with such a token is answered 401.
	UsageReporters UsageReporterAuthenticator
	// RunnerAuth checks the bearer token of the runner connection. Without it a
	// mounted runner connection answers 401 to every request.
	RunnerAuth RunnerAuthenticator
	// RunReadAuth checks the read token of an agent run. Without it a read
	// token is treated like any other request without a session: 401.
	RunReadAuth RunReadAuthenticator
	// Orchestrator checks the token of the orchestrator and performs its writes.
	// Without it a request with such a token is answered 401.
	Orchestrator Orchestrator
	// LoginLimiter limits the login routes per client address. The default
	// allows 30 requests per minute.
	LoginLimiter *auth.Limiter
	// ClientIPHeader names the header a trusted proxy sets to the address of
	// the client, for the limit of the login routes. Empty uses the address
	// of the connection.
	ClientIPHeader string
	// Events serves the stream of events at /v1/events. Without a bus the
	// route is not mounted.
	Events events.Bus
	// EventsKeepAlive is how often the stream sends a comment line. The
	// default is 20 seconds.
	EventsKeepAlive time.Duration
	// Routes are handlers the router mounts by hand, for the websockets and
	// streams the contract generates no code for. A route under /v1 needs a
	// session like any other, except the runner connection, which has its own
	// check (RunnerAuth).
	Routes []Route
	// EventsPerUser is how many event streams one user may keep open. The
	// default is 20.
	EventsPerUser int
	// Incoming serves the webhooks of the sources at /v1/hooks/github and
	// /v1/hooks/linear. Without it they are not mounted.
	Incoming *incoming.Service
	// HookLimiter limits the webhooks per client address. The default allows
	// 600 deliveries per minute.
	HookLimiter *auth.Limiter
	// BodyReadTimeout is how long a non-streaming request has to send its
	// body. The default is 30 seconds.
	BodyReadTimeout time.Duration
}

// New builds the handler of the API with its middleware.
func New(opts Options) (http.Handler, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	opts.Logger = RequestLogger(opts.Logger)
	if opts.NewID == nil {
		opts.NewID = NewRequestID
	}
	if opts.API == nil {
		opts.API = &Server{}
	}
	if opts.Lifecycle == nil {
		opts.Lifecycle = NewLifecycle()
	}
	if opts.BodyReadTimeout == 0 {
		opts.BodyReadTimeout = defaultBodyTimeout
	}

	if opts.Sessions == nil {
		return nil, errors.New("httpserver: Sessions is required")
	}
	if opts.LoginLimiter == nil {
		opts.LoginLimiter = auth.NewLimiter(loginRateLimit, loginRateWindow, nil)
	}

	for _, rt := range opts.Routes {
		if !routePattern.MatchString(rt.Pattern) || rt.Handler == nil {
			return nil, fmt.Errorf("httpserver: route %q needs a handler and a pattern like \"GET /v1/path\"", rt.Pattern)
		}
	}

	validate, err := requestValidation()
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("GET /readyz", readyz(opts.Database, opts.Lifecycle))

	// The strict handler maps every error of an operation to a Problem.
	si := gen.NewStrictHandlerWithOptions(opts.API, []gen.StrictMiddlewareFunc{orchestratorWrites(opts.Orchestrator), tokenFields, withRequest}, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  requestError,
		ResponseErrorHandlerFunc: WriteProblem,
	})
	gen.HandlerWithOptions(si, gen.StdHTTPServerOptions{
		BaseURL:          apiBasePath,
		BaseRouter:       mux,
		ErrorHandlerFunc: requestError,
		// Attached to every operation: it runs for exactly the requests this router serves.
		Middlewares: []gen.MiddlewareFunc{gen.MiddlewareFunc(validate)},
	})
	for _, rt := range opts.Routes {
		mux.Handle(rt.Pattern, rt.Handler)
	}
	if opts.Incoming != nil {
		if opts.HookLimiter == nil {
			opts.HookLimiter = auth.NewLimiter(hookRateLimit, hookRateWindow, nil)
		}
		for _, rt := range hookRoutes(opts.Incoming, opts.HookLimiter, opts.ClientIPHeader) {
			mux.Handle(rt.Pattern, rt.Handler)
		}
	}
	// The event stream is mounted here by hand, and the routes of Options.Routes
	// with it.
	// A stream or websocket handler must select on ShuttingDown(ctx) and end when
	// it fires, or the shutdown waits for it until the deadline. An exemption for
	// such a route, like the Origin rule of the runner connection, must go by the
	// matched pattern (r.Pattern), not by the decoded path of the request.

	if opts.Events != nil {
		keepAlive := opts.EventsKeepAlive
		if keepAlive <= 0 {
			keepAlive = defaultKeepAlive
		}
		perUser := opts.EventsPerUser
		if perUser == 0 {
			perUser = defaultStreamsPerUser
		}
		mux.Handle(patternEvents, eventsHandler(opts.Events, keepAlive, perUser))
	}

	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		notMatched(mux, w, r)
	})

	route := func(r *http.Request) string {
		if _, pattern := mux.Handler(r); pattern != "" {
			return pattern
		}
		return "unmatched"
	}

	return chain(router,
		requestIDMiddleware(opts.Logger, opts.NewID),
		observeMiddleware(opts.Metrics, route),
		recoverMiddleware(),
		securityHeadersMiddleware(),
		hostMiddleware(opts.AllowedHosts),
		corsMiddleware(opts.AllowedOrigins),
		originMiddleware(opts.AllowedOrigins, route),
		rateLimitMiddleware(opts.LoginLimiter, opts.ClientIPHeader, route),
		sessionMiddleware(opts.Sessions, opts.Tokens, opts.UsageReporters, opts.RunnerAuth, opts.RunReadAuth, opts.Orchestrator, route),
		bodyLimitMiddleware(opts.BodyReadTimeout),
	), nil
}

// statusProbe records what a handler would answer, without answering.
type statusProbe struct {
	header http.Header
	status int
}

func (p *statusProbe) Header() http.Header         { return p.header }
func (p *statusProbe) Write(b []byte) (int, error) { return len(b), nil }
func (p *statusProbe) WriteHeader(status int)      { p.status = status }

// notMatched answers a request no route matches: 405 with Allow when the path
// exists for other methods, 404 otherwise.
func notMatched(mux *http.ServeMux, w http.ResponseWriter, r *http.Request) {
	h, _ := mux.Handler(r)
	probe := &statusProbe{header: http.Header{}}
	h.ServeHTTP(probe, r)
	if probe.status == http.StatusMethodNotAllowed {
		e := *ErrMethodNotAllowed
		e.Header = http.Header{"Allow": probe.header.Values("Allow")}
		WriteProblem(w, r, &e)
		return
	}
	WriteProblem(w, r, ErrNotFound)
}

// NewServer wraps a handler in an http.Server with the timeouts every
// server of the process uses. There is no read or write timeout on the
// server, because the websocket and the event stream live longer than any
// fixed value. A request body gets its own deadline in the middleware.
func NewServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
}
