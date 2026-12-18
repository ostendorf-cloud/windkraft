// SPDX-License-Identifier: Elastic-2.0

package static

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	// ShutdownTimeout is how long running requests get to finish after the
	// server was told to stop.
	ShutdownTimeout = 10 * time.Second

	maxHeaderBytes = 16 << 10
	// writeWindow is how long one write may take. Every write that succeeds
	// moves the deadline, so a slow client that makes progress is not cut.
	writeWindow   = 15 * time.Second
	headerRequest = "X-Request-ID"
	hstsValue     = "max-age=31536000; includeSubDomains"
)

type ctxKey int

const keyLogger ctxKey = iota

func loggerFrom(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(keyLogger).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}

// Handler is the whole server: request ID and log line, security headers,
// method check, health endpoint and the app.
func Handler(app *App, cfg Config, logger *slog.Logger, metrics *Metrics) http.Handler {
	base := cfg.BasePath
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == healthPath || (base != "" && r.URL.Path == base+healthPath) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		if base != "" {
			switch {
			case r.URL.Path == base:
				target := base + "/"
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				// The target starts with the configured path, so it stays on this host.
				http.Redirect(w, r, target, http.StatusMovedPermanently) //nolint:gosec // Not an open redirect.
				return
			case strings.HasPrefix(r.URL.Path, base+"/"):
				inner := r.Clone(r.Context())
				inner.URL.Path = strings.TrimPrefix(r.URL.Path, base)
				inner.URL.RawPath = ""
				r = inner
			default:
				// The site lives below its base path only.
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
		}
		app.ServeHTTP(w, r)
	})
	h = methodMiddleware(h)
	// The web app is behind a sign-in: no search engine indexes any answer of it. A site is public.
	h = securityHeaders(h, app.BaseCSP(), cfg.BehindTLSProxy, !cfg.Site)
	return observe(h, logger, metrics)
}

// methodMiddleware answers everything but GET and HEAD with 405.
func methodMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// securityHeaders sets the headers of every answer. A document overrides the
// policy with its own, which holds the hashes of its inline code.
func securityHeaders(next http.Handler, csp string, behindTLSProxy, noindex bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if noindex {
			h.Set("X-Robots-Tag", "noindex, nofollow")
		}
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if behindTLSProxy || r.TLS != nil {
			h.Set("Strict-Transport-Security", hstsValue)
		}
		next.ServeHTTP(w, r)
	})
}

// recorder remembers the status and the size of an answer.
type recorder struct {
	http.ResponseWriter
	rc     *http.ResponseController
	status int
	bytes  int
}

// extendDeadline gives the answer another writeWindow to make progress.
func (r *recorder) extendDeadline() {
	_ = r.rc.SetWriteDeadline(time.Now().Add(writeWindow)) // Not every writer supports it.
}

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	r.extendDeadline()
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the real writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// observe sets the request ID and writes one log line per request. The probe
// of the health check logs at debug level.
func observe(next http.Handler, logger *slog.Logger, metrics *Metrics) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get(headerRequest)
		if !validRequestID(id) {
			id = newRequestID()
		}
		w.Header().Set(headerRequest, id)
		reqLogger := logger.With("request_id", id)
		ctx := context.WithValue(r.Context(), keyLogger, reqLogger)
		r = r.WithContext(ctx)

		rec := &recorder{ResponseWriter: w, rc: http.NewResponseController(w)}
		rec.extendDeadline()
		defer func() {
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			if metrics != nil {
				metrics.observe(r.URL.Path, status, time.Since(start))
			}
			level := slog.LevelInfo
			switch {
			case r.URL.Path == healthPath:
				level = slog.LevelDebug
			case status >= http.StatusInternalServerError:
				level = slog.LevelError
			}
			reqLogger.Log(ctx, level, "request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"bytes", rec.bytes,
				"duration_ms", time.Since(start).Milliseconds(),
			)
		}()
		next.ServeHTTP(rec, r)
	})
}

func validRequestID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
		default:
			return false
		}
	}
	return true
}

func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(b[:])
}

// NewServer returns the HTTP server with its timeouts and its size limit for
// headers.
func NewServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    maxHeaderBytes,
	}
}

// Service is a server with the listener it serves on.
type Service struct {
	Server   *http.Server
	Listener net.Listener
}

// Run serves every service until ctx ends or one fails, then stops accepting
// and waits for running requests up to ShutdownTimeout. A clean stop returns
// nil.
func Run(ctx context.Context, logger *slog.Logger, services ...Service) error {
	failed := make(chan error, len(services))
	for _, svc := range services {
		logger.InfoContext(ctx, "listening", "addr", svc.Listener.Addr().String())
		go func() {
			if err := svc.Server.Serve(svc.Listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				failed <- fmt.Errorf("serve %s: %w", svc.Server.Addr, err)
			}
		}()
	}

	var runErr error
	select {
	case <-ctx.Done():
		logger.InfoContext(ctx, "shutting down")
	case runErr = <-failed:
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
	defer cancel()
	for _, svc := range services {
		if err := svc.Server.Shutdown(shutdownCtx); err != nil {
			_ = svc.Server.Close()
			runErr = errors.Join(runErr, fmt.Errorf("shut down %s: %w", svc.Server.Addr, err))
		}
	}
	return runErr
}

// Healthcheck calls /healthz of the server that listens on listenAddr. It is
// the container health check: the image has no shell and no curl.
func Healthcheck(ctx context.Context, listenAddr string) error {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return fmt.Errorf("parse listen address: %w", err)
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+healthPath, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("call healthz: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz answered %d", resp.StatusCode)
	}
	return nil
}
