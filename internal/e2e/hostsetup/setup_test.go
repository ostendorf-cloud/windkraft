// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

package hostsetup

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/app"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/rentals/hetznertest"
)

const (
	// version is what the server and the runner of the test report. No release has it.
	version        = "999.0.0"
	runnerName     = "host-setup"
	connectTimeout = 60 * time.Second
	// noLogin is what the check of the runner says on a host without a GitHub token.
	noLogin = "gh is not logged in"
)

// unchanging are the steps that change nothing on the host, so a repeat does not say "already done"
// for them: the system check, the plugins (none are chosen), the old build cache (a new host has
// none), the sign-in hint and the smoke run,
// which runs every time. Every other step, a new one too, has to say it. A step that applied a
// change does not say it, so this also proves that the second setup applied nothing, except
// runner-check: its apply runs every time. The snapshots show that the files stayed as they were.
var unchanging = []string{"connect", "privileges", "os", "arch", "systemd", "disk", "plugins", "old-caches", "sign-in", "connected", "smoke-run"}

// startServer starts the server stack in this process and returns a client with an API token and the
// address it listens on. publicURL is what a runner connects to.
func startServer(t *testing.T, publicURL string, project *hetznertest.Cloud) (*windkraftcli.Client, string, *pgxpool.Pool) {
	t.Helper()
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	user := auth.User{ID: uuid.New(), Login: "tester"}
	if _, err := pool.Exec(t.Context(), `INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES ($1, 1, 'tester', 'https://example.com/a.png', now(), now())`, user.ID); err != nil {
		t.Fatalf("add the user: %v", err)
	}
	secret := make([]byte, config.HostsSecretLen)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	const origin = "http://app.test"
	cfg := config.Config{
		AllowedOrigins: []string{origin}, AllowedHosts: []string{"127.0.0.1"},
		Auth: config.Auth{
			GitHubClientID: "hostsetup", GitHubClientSecret: "hostsetup-secret", AllowedLogins: []string{user.Login}, PublicURL: publicURL,
			SessionLifetime: config.DefaultSessionLifetime, SessionIdleTimeout: config.DefaultSessionIdleTimeout, InsecureCookies: true,
		},
		Recordings: config.Recordings{DataDir: t.TempDir(), Retention: config.DefaultRecordingRetention},
		Usage:      config.Usage{Retention: config.DefaultUsageRetention},
		Hosts:      config.Hosts{Secret: config.Secret(base64.StdEncoding.EncodeToString(secret))},
		Hetzner:    config.Hetzner{Token: hetznertest.Token},
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	tokens, err := auth.New(auth.Options{Config: cfg.Auth, Origin: origin, DB: pool, Logger: logger})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	lifecycle := httpserver.NewLifecycle()
	a, err := app.New(app.Options{Config: cfg, Pool: pool, Logger: logger, Auth: tokens, Lifecycle: lifecycle, Version: version, HetznerEndpoint: project.URL})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	api, err := httpserver.Listen(ctx, httpserver.NewServer("127.0.0.1:0", a.Handler))
	if err != nil {
		cancel()
		t.Fatalf("listen: %v", err)
	}
	a.Start(ctx)
	done := make(chan error, 1)
	go func() { done <- httpserver.Run(ctx, logger, 10*time.Second, 0, lifecycle, api) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done: //nolint:errcheck // The result of Run is the shutdown, not a fault of the test.
		case <-time.After(30 * time.Second):
			t.Error("the server did not stop")
		}
		if err := a.Close(context.Background()); err != nil {
			t.Errorf("close the server: %v", err)
		}
	})
	apiToken, _, err := tokens.CreateAPIToken(t.Context(), user, "host-setup", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	addr := api.Listener.Addr().String()
	return windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + addr, Token: windkraftcli.Secret(apiToken)}, "hostsetup"), addr, pool
}

// newKey makes an ed25519 key, as a signer and in the OpenSSH form.
func newKey(t *testing.T) (ssh.Signer, string) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "host-setup test")
	if err != nil {
		t.Fatal(err)
	}
	return signer, string(pem.EncodeToMemory(block))
}

// setupForm is the form of the setup: every agent program and made-up git values.
func setupForm(t *testing.T, token string) gen.HostSetup {
	t.Helper()
	repository := os.Getenv("GITHUB_REPOSITORY")
	if repository == "" {
		repository = "octocat/Hello-World"
	}
	_, signingKey := newKey(t)
	runner, name, email, yes := runnerName, "Host Setup Test", "host-setup@example.com", true
	form := gen.HostSetup{
		RunnerName: &runner, Agents: &gen.HostSetupAgents{Codex: &yes, Antigravity: &yes},
		AllowedRepositories: &[]string{repository}, GitName: &name, GitEmail: &email, SigningKey: &signingKey,
		Plugins: &[]gen.HostSetupPlugin{},
	}
	if token != "" {
		form.GhToken = &token
	}
	return form
}

// hide removes the token from text that goes into the log.
func hide(text, token string) string {
	if token == "" {
		return text
	}
	return strings.ReplaceAll(text, token, "[hidden]")
}

// operate runs one operation of the host to its end and logs each step with its duration.
func operate(t *testing.T, client *windkraftcli.Client, hostID uuid.UUID, token, what string, start gen.HostOperationStart) gen.HostOperation {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
	defer cancel()
	op, err := client.StartHostOperation(ctx, hostID, start)
	if err != nil {
		t.Fatalf("start the %s: %s", what, hide(err.Error(), token))
	}
	done, err := client.WaitHostOperation(ctx, hostID, op.Id, 500*time.Millisecond, func(s gen.HostStep) {
		if s.StartedAt == nil || s.EndedAt == nil {
			return
		}
		t.Logf("%s: %s %s after %s: %s", what, s.Key, s.State, s.EndedAt.Sub(*s.StartedAt).Round(100*time.Millisecond), hide(s.Message, token))
	})
	if err != nil {
		t.Fatalf("wait for the %s: %v", what, err)
	}
	return done
}

func step(t *testing.T, op gen.HostOperation, key string) gen.HostStep {
	t.Helper()
	for _, s := range op.Steps {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("the operation has no step %s", key)
	return gen.HostStep{}
}

// succeeded stops the test when a step of the operation did not succeed.
func succeeded(t *testing.T, op gen.HostOperation) {
	t.Helper()
	for _, s := range op.Steps {
		if s.State != gen.HostStepStateSucceeded {
			t.Fatalf("the step %s is %s", s.Key, s.State)
		}
	}
	if op.State != gen.HostOperationStateSucceeded || len(op.Steps) == 0 {
		t.Fatalf("the operation is %s with %d steps", op.State, len(op.Steps))
	}
}

// failedAtRunnerCheck is the result on a host without a GitHub token: every step before the check of
// the runner succeeds, and that check fails because gh has no login.
func failedAtRunnerCheck(t *testing.T, op gen.HostOperation) {
	t.Helper()
	for _, s := range op.Steps {
		if s.Key != "runner-check" {
			if s.State != gen.HostStepStateSucceeded {
				t.Fatalf("the step %s is %s", s.Key, s.State)
			}
			continue
		}
		if s.State != gen.HostStepStateFailed || !strings.Contains(s.Message, noLogin) {
			t.Fatalf("runner-check must fail with %q, got %s: %s", noLogin, s.State, s.Message)
		}
		return
	}
	t.Fatal("the operation has no step runner-check")
}

// triedNoProgram checks the smoke run of a host where no program is signed in: it names each one
// as not tried, warns about nothing and starts no agent. That it says so proves that systemd-run
// started the check with the environment files of the service. It does not prove a run of an agent.
func triedNoProgram(t *testing.T, op gen.HostOperation) {
	t.Helper()
	s := step(t, op, "smoke-run")
	if s.State != gen.HostStepStateSucceeded || !strings.HasPrefix(s.Message, "Not tried, because not signed in: ") || strings.Contains(s.Message, "warning:") {
		t.Errorf("smoke-run is %s: %s", s.State, s.Message)
	}
	for _, program := range []string{"claude", "codex", "antigravity"} {
		if !strings.Contains(s.Message, program) {
			t.Errorf("smoke-run does not name %s: %s", program, s.Message)
		}
	}
}

// connectedNow looks once, without waiting: an update that succeeded leaves the runner connected
// and resumed.
func connectedNow(t *testing.T, client *windkraftcli.Client) {
	t.Helper()
	runners, err := client.ListRunners(t.Context())
	if err != nil {
		t.Fatalf("ListRunners: %v", err)
	}
	for _, r := range runners {
		if r.Name == runnerName {
			if !r.Connected || !r.Enabled {
				t.Errorf("after the update the runner is connected = %v, enabled = %v", r.Connected, r.Enabled)
			}
			return
		}
	}
	t.Errorf("no runner %s after the update", runnerName)
}

// waitConnected waits until the runner of the host is connected with the version of the test. A
// service that systemd calls active may still stop a second later.
func waitConnected(t *testing.T, client *windkraftcli.Client) {
	t.Helper()
	deadline := time.Now().Add(connectTimeout)
	for {
		runners, err := client.ListRunners(t.Context())
		if err != nil {
			t.Fatalf("ListRunners: %v", err)
		}
		seen := "no runner " + runnerName
		for _, r := range runners {
			if r.Name != runnerName {
				continue
			}
			got := ""
			if r.Version != nil {
				got = strings.TrimPrefix(*r.Version, "v")
			}
			if r.Connected && got == version {
				t.Logf("the runner is connected with the version %s", version)
				return
			}
			seen = fmt.Sprintf("connected %t, version %q", r.Connected, got)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the runner did not connect with the version %s within %s: %s", version, connectTimeout, seen)
		}
		time.Sleep(time.Second)
	}
}
