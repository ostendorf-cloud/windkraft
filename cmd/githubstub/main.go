// SPDX-License-Identifier: Elastic-2.0

// Command githubstub is a stand-in for GitHub OAuth for local development. It
// approves every sign-in as one configured test user. Never run it in
// production.
package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/githubstub"
)

const usage = "usage: githubstub <serve|healthcheck|app-key FILE|version|--version>"

// Set by the linker: -X main.version=... -X main.revision=...
var (
	version  = "dev"
	revision = "unknown"
)

// versionLine is what `version` and `--version` print.
func versionLine() string { return fmt.Sprintf("githubstub %s (%s)", version, revision) }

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
	if len(args) == 2 && args[0] == "app-key" {
		if err := writeAppKey(args[1]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if len(args) != 1 || (args[0] != "serve" && args[0] != "healthcheck" && args[0] != "version" && args[0] != "--version") {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Println(versionLine())
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	addr := env("LISTEN_ADDR", "127.0.0.1:8081")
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
	redirect := env("REDIRECT_URI", "")
	if err := checkRedirectURI(redirect); err != nil {
		return err
	}
	id, err := strconv.ParseInt(env("USER_ID", "583231"), 10, 64)
	if err != nil || id <= 0 {
		return errors.New("GITHUBSTUB_USER_ID must be a positive number")
	}
	if path := env("APP_KEY_FILE", ""); path != "" {
		if err := writeAppKey(path); err != nil {
			return err
		}
	}
	stub := githubstub.New(githubstub.Config{
		ClientID:     env("CLIENT_ID", "windkraft-local"),
		ClientSecret: env("CLIENT_SECRET", "windkraft-local-secret"),
		RedirectURI:  redirect,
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

// writeAppKey writes a new private key for the local GitHub App, unless the
// file is there. No key is part of the repository.
func writeAppKey(path string) error {
	if _, err := os.Stat(path); err == nil { //nolint:gosec // The path is given by the developer who runs the stand-in.
		return nil
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return fmt.Errorf("make the key of the App: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil { //nolint:gosec // As above.
		return fmt.Errorf("make the folder of the key: %w", err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if err := os.WriteFile(path, data, 0o600); err != nil { //nolint:gosec // As above.
		return fmt.Errorf("write the key of the App: %w", err)
	}
	return nil
}

// singleLabel matches a host name without dots that starts with a letter.
var singleLabel = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*$`)

// checkRedirectURI makes the stand-in refuse to run for a real host: it
// approves every sign-in, so the callback must be on this machine or on a
// host name without dots, like a Compose service.
func checkRedirectURI(raw string) error {
	if raw == "" {
		return errors.New("GITHUBSTUB_REDIRECT_URI is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("GITHUBSTUB_REDIRECT_URI is not a URL")
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if host == "localhost" || (ip != nil && ip.IsLoopback()) || (ip == nil && singleLabel.MatchString(host)) {
		return nil
	}
	return errors.New("GITHUBSTUB_REDIRECT_URI must point to localhost, a loopback address or a host name without dots")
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
