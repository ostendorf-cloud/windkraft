// SPDX-License-Identifier: Elastic-2.0

// Package httpserver builds the HTTP side of the server: the router, the
// middleware, the health endpoints and the metrics.
package httpserver

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const (
	apiBasePath       = "/api/v1"
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	readyTimeout      = 2 * time.Second
)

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
}

// New builds the handler of the API with its middleware.
func New(opts Options) http.Handler {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.NewID == nil {
		opts.NewID = NewRequestID
	}
	if opts.API == nil {
		opts.API = &Server{}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("GET /readyz", readyz(opts.Database))

	// The strict handler maps every error of an operation to a Problem.
	si := gen.NewStrictHandlerWithOptions(opts.API, nil, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  requestError,
		ResponseErrorHandlerFunc: WriteProblem,
	})
	gen.HandlerWithOptions(si, gen.StdHTTPServerOptions{
		BaseURL:          apiBasePath,
		BaseRouter:       mux,
		ErrorHandlerFunc: requestError,
	})
	// Websocket and event stream operations are mounted here by hand in later steps.

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		WriteProblem(w, r, ErrNotFound)
	})

	route := func(r *http.Request) string {
		if _, pattern := mux.Handler(r); pattern != "" && pattern != "/" {
			return pattern
		}
		return "unmatched"
	}

	return chain(mux,
		requestIDMiddleware(opts.Logger, opts.NewID),
		observeMiddleware(opts.Metrics, route),
		recoverMiddleware(),
		hostMiddleware(opts.AllowedHosts),
		securityHeadersMiddleware(),
		corsMiddleware(opts.AllowedOrigins),
		originMiddleware(opts.AllowedOrigins),
		bodyLimitMiddleware(),
	)
}

// NewServer wraps a handler in an http.Server with the timeouts every
// server of the process uses. There is no read or write timeout, because the
// websocket and the event stream live longer than any fixed value.
func NewServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
}
