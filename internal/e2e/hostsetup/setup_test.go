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
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/app"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
)

const (
	latestRelease  = "https://github.com/ostendorf-cloud/windkraft/releases/latest"
	runnerName     = "host-setup"
	connectTimeout = 60 * time.Second
	// noLogin is what the check of the runner says on a host without a GitHub token.
	noLogin = "gh is not logged in"
)

// unchanging are the steps that change nothing on the host, so a repeat does not say "already done"
// for them: the system check, the plugins (none are chosen) and the sign-in hint. Every other step,
// a new one too, has to say it. The message alone does not prove that a step wrote nothing: a step
// that applies its change again reports the check that follows, which says the same. The snapshots
// of the files show that.
var unchanging = []string{"connect", "privileges", "os", "arch", "systemd", "disk", "plugins", "sign-in"}

// TestSetupOfARealHost checks a host, sets it up, waits for its runner and sets it up again.
func TestSetupOfARealHost(t *testing.T) {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" && os.Getenv("CI") != "" {
		t.Fatal("CI is set and GITHUB_TOKEN is not: the start of the runner service would go untested")
	}
	release := latestVersion(t)
	// The note is part of the output of every run, so a red job explains itself.
	limit := fmt.Sprintf("Known limit: the setup installs the released runner %s, not the one of this tree. A change that adds a key "+
		"to config.yaml of the runner or raises the runner protocol fails here until the next release. An outage of an apt "+
		"repository or of a download fails here too.", release)
	t.Log(limit)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(limit)
		}
	})
	if token == "" {
		t.Logf("GITHUB_TOKEN is not set: the check of the runner has to fail with %q, and the service start is not tested", noLogin)
	}

	host := startContainer(t)
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		for _, args := range [][]string{
			{"systemctl", "--failed", "--no-pager"},
			{"journalctl", "--no-pager", "--lines", "200", "--unit", "windkraft-runner", "--unit", "ssh"},
		} {
			out, err := host.command(ctx, append([]string{"exec", host.name}, args...)...)
			t.Logf("%s (error: %v)\n%s", strings.Join(args, " "), err, hide(out, token))
		}
	})

	// The way back to the server: the runner takes plain HTTP on loopback only, so the container
	// listens on its own loopback and SSH brings each connection to the server of the test.
	testKey, _ := newKey(t)
	host.authorize(t, string(ssh.MarshalAuthorizedKey(testKey.PublicKey())))
	tunnel, err := host.dial(t, testKey).Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen in the container: %v", err)
	}
	t.Cleanup(func() { _ = tunnel.Close() })
	_, tunnelPort, err := net.SplitHostPort(tunnel.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	client, addr := startServer(t, release, "http://127.0.0.1:"+tunnelPort)
	go forward(context.WithoutCancel(t.Context()), tunnel, addr)

	created, err := client.CreateHost(t.Context(), gen.HostCreate{Name: "host-setup", Address: "127.0.0.1", Port: &host.port, LoginUser: loginUser, KeySource: gen.Generate})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	host.authorize(t, created.PublicKey)

	// The first check stops at the unknown host key.
	first := operate(t, client, created.Id, token, "first check", gen.HostOperationStart{Kind: gen.HostOperationKindCheck})
	if s := step(t, first, "connect"); s.State != gen.HostStepStateFailed {
		t.Fatalf("the first check must fail at connect, got %s: %s", s.State, s.Message)
	}
	offered, err := client.GetHost(t.Context(), created.Id)
	if err != nil || offered.PendingHostKeyFingerprint == nil {
		t.Fatalf("no host key is offered: %+v, %v", offered, err)
	}
	if known := host.fingerprints(t); !slices.Contains(known, *offered.PendingHostKeyFingerprint) {
		t.Fatalf("the offered fingerprint %s is none of the host: %v", *offered.PendingHostKeyFingerprint, known)
	}
	if _, err := client.ConfirmHostKey(t.Context(), created.Id, *offered.PendingHostKeyFingerprint); err != nil {
		t.Fatalf("ConfirmHostKey: %v", err)
	}
	succeeded(t, operate(t, client, created.Id, token, "second check", gen.HostOperationStart{Kind: gen.HostOperationKindCheck}))

	form := setupForm(t, token)
	setup := gen.HostOperationStart{Kind: gen.HostOperationKindSetup, Setup: &form}
	expect := succeeded
	if token == "" {
		expect = failedAtRunnerCheck
	}
	expect(t, operate(t, client, created.Id, token, "first setup", setup))
	if token != "" {
		waitConnected(t, client, release)
	}

	before := host.snapshot(t, token != "")
	again := operate(t, client, created.Id, token, "second setup", setup)
	expect(t, again)
	unchanged(t, before, host.snapshot(t, token != ""))
	for _, s := range again.Steps {
		// A step that failed or was skipped was judged by expect.
		if s.State != gen.HostStepStateSucceeded || slices.Contains(unchanging, s.Key) {
			continue
		}
		if !strings.Contains(s.Message, "already done") {
			t.Errorf("the step %s of the second setup does not say already done: %s", s.Key, s.Message)
		}
	}
}

// latestVersion is the version of the latest release, without a leading v. The server of the test
// reports it, because only the archives of a release that exists can be installed. The chart is no
// source for it: the release pull request raises its version before the release exists.
func latestVersion(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, latestRelease, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("read the latest release: %v", err)
	}
	_ = resp.Body.Close()
	_, version, ok := strings.Cut(resp.Header.Get("Location"), "/releases/tag/v")
	if !ok {
		t.Fatalf("read the latest release: %s answered %s without a tag", latestRelease, resp.Status)
	}
	return version
}

// startServer starts the server stack in this process and returns a client with an API token and the
// address it listens on. publicURL is what a runner connects to.
func startServer(t *testing.T, version, publicURL string) (*windkraftcli.Client, string) {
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
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	tokens, err := auth.New(auth.Options{Config: cfg.Auth, Origin: origin, DB: pool, Logger: logger})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	lifecycle := httpserver.NewLifecycle()
	a, err := app.New(app.Options{Config: cfg, Pool: pool, Logger: logger, Auth: tokens, Lifecycle: lifecycle, Version: version})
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
	apiToken, _, err := tokens.CreateAPIToken(t.Context(), user, "host-setup", nil)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	addr := api.Listener.Addr().String()
	return windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + addr, Token: windkraftcli.Secret(apiToken)}, "hostsetup"), addr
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
	name, email, yes := "Host Setup Test", "host-setup@example.com", true
	form := gen.HostSetup{
		RunnerName: runnerName, Agents: gen.HostSetupAgents{Codex: &yes, Antigravity: &yes},
		AllowedRepositories: []string{repository}, GitName: &name, GitEmail: &email, SigningKey: &signingKey,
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

// waitConnected waits until the runner of the host is connected with the release. A service that
// systemd calls active may still stop a second later.
func waitConnected(t *testing.T, client *windkraftcli.Client, release string) {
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
			version := ""
			if r.Version != nil {
				version = strings.TrimPrefix(*r.Version, "v")
			}
			if r.Connected && version == release {
				t.Logf("the runner is connected with the version %s", release)
				return
			}
			seen = fmt.Sprintf("connected %t, version %q", r.Connected, version)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the runner did not connect with the version %s within %s: %s", release, connectTimeout, seen)
		}
		time.Sleep(time.Second)
	}
}
