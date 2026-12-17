// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

// ShutdownTimeout is how long running requests get to finish after the
// server was told to stop.
const ShutdownTimeout = 25 * time.Second

// Run serves every server until ctx ends or one of them fails. Then it stops
// accepting, waits for running requests up to the deadline and returns. A
// clean stop returns nil.
func Run(ctx context.Context, logger *slog.Logger, deadline time.Duration, servers ...*http.Server) error {
	failed := make(chan error, len(servers))
	var wg sync.WaitGroup
	for _, s := range servers {
		lc := net.ListenConfig{}
		ln, err := lc.Listen(ctx, "tcp", s.Addr)
		if err != nil {
			return fmt.Errorf("listen on %s: %w", s.Addr, err)
		}
		logger.InfoContext(ctx, "listening", "addr", ln.Addr().String())
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				failed <- fmt.Errorf("serve %s: %w", s.Addr, err)
			}
		}()
	}

	var runErr error
	select {
	case <-ctx.Done():
		logger.InfoContext(ctx, "shutting down")
	case runErr = <-failed:
	}

	// The signal context is done by now, so the deadline has its own root.
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deadline)
	defer cancel()
	for _, s := range servers {
		if err := s.Shutdown(shutdownCtx); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("shut down %s: %w", s.Addr, err))
			_ = s.Close()
		}
	}
	wg.Wait()
	return runErr
}
