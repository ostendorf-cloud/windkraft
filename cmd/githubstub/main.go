// SPDX-License-Identifier: Elastic-2.0

// Command githubstub is a stand-in for GitHub OAuth for local development. It
// approves every sign-in as one configured test user. Never run it in
// production.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/githubstub"
)

const usage = "usage: githubstub <serve|healthcheck>"

func main() {
	os.Exit(run(os.Args[1:]))
}

func env(name, fallback string) string {
	if v := os.Getenv("GITHUBSTUB_" + name); v != "" {
		return v
	}
	return fallback
}

func run(args []string) int {
	if len(args) != 1 || (args[0] != "serve" && args[0] != "healthcheck") {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	addr := env("LISTEN_ADDR", ":8081")
	var err error
	if args[0] == "healthcheck" {
		err = healthcheck(ctx, addr)
	} else {
		err = serve(ctx, logger, addr)
	}
	if err != nil {
		logger.ErrorContext(ctx, "command failed", "command", args[0], "error", err)
		return 1
	}
	return 0
}

func serve(ctx context.Context, logger *slog.Logger, addr string) error {
	id, err := strconv.ParseInt(env("USER_ID", "583231"), 10, 64)
	if err != nil || id <= 0 {
		return errors.New("GITHUBSTUB_USER_ID must be a positive number")
	}
	stub := githubstub.New(githubstub.Config{
		ClientID:     env("CLIENT_ID", "windkraft-local"),
		ClientSecret: env("CLIENT_SECRET", "windkraft-local-secret"),
		RedirectURI:  env("REDIRECT_URI", ""),
		User: githubstub.User{
			ID: id, Login: env("LOGIN", "octocat"), Name: env("NAME", "Mona Lisa"),
			AvatarURL: env("AVATAR_URL", "https://github.githubassets.com/images/gravatars/gravatar-user-420.png"),
		},
	})
	srv := &http.Server{Addr: addr, Handler: stub.Handler(), ReadHeaderTimeout: 10 * time.Second}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	logger.InfoContext(ctx, "listening", "addr", ln.Addr().String(), "login", env("LOGIN", "octocat"))
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

// healthcheck calls /healthz on the own listen port.
func healthcheck(ctx context.Context, addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen address: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/healthz", nil)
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
