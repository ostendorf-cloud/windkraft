// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/hostservice"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

// commandEnv is a server with hosts, a runner hub and an address a service can connect to.
type commandEnv struct {
	hub *runnerhub.Hub
	*env
	url    string
	client *http.Client
}

func newCommandEnv(t *testing.T) *commandEnv {
	t.Helper()
	return newCommandEnvOn(t, dbtest.NewMigrated(t))
}

// connectedHub is the real hub for hosts whose runner program never runs in these tests: it
// lists every enabled runner as connected, so that a setup does not wait for one.
type connectedHub struct {
	*runnerhub.Hub
	pool *pgxpool.Pool
}

func (h connectedHub) Connected() []engine.ConnectedRunner {
	rows, err := h.pool.Query(context.Background(), `SELECT id FROM runners WHERE enabled`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []engine.ConnectedRunner
	for rows.Next() {
		var c engine.ConnectedRunner
		if rows.Scan(&c.ID) == nil {
			out = append(out, c)
		}
	}
	return out
}

// newCommandEnvOn is the server on a database that a test has prepared.
func newCommandEnvOn(t *testing.T, databaseURL string, apiOptions ...httpserver.APIOption) *commandEnv {
	t.Helper()
	e := newEnvOn(t, databaseURL, nil, nil, nil, nil, nil, append(apiOptions, httpserver.WithHostsKey(bytes.Repeat([]byte{9}, 32)))...)
	store, err := runnerhub.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	shutdown := make(chan struct{})
	hub, err := runnerhub.New(runnerhub.Options{
		Pool: e.pool, Reports: engine.NewService(engine.Options{Pool: e.pool, Bus: e.bus, Logger: e.logger}).Reports(),
		Store: store, Bus: e.bus, Logger: e.logger, Shutdown: shutdown,
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /v1/runner/connect", hub.ServeConnect())
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		r.Host = host
		e.h.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(mux)
	// Cleanups run last first: the connections end, then the server closes.
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		close(shutdown)
		hub.Wait(context.Background())
	})

	steps, err := setup.New(setup.Options{Version: "1.2.3", ServerURL: srv.URL, Registrar: e.api.Hosts().Registrar()})
	if err != nil {
		t.Fatal(err)
	}
	e.api.Hosts().SetSetup(steps)
	e.api.Hosts().SetHub(connectedHub{Hub: hub, pool: e.pool})
	e.api.Hosts().SetCommand("1.2.3", srv.URL)
	hub.SetHosts(e.api.Hosts())
	return &commandEnv{hub: hub, env: e, url: srv.URL, client: srv.Client()}
}

// endsInAnHour accepts a minute more than the hour a command is valid, because the
// wall clock can step back between the reading of the server and the check.
func endsInAnHour(ends, now time.Time) bool {
	return ends.Sub(now) <= time.Hour+time.Minute
}

func TestEndsInAnHour(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct {
		name string
		left time.Duration
		want bool
	}{
		{"the clock did not move", time.Hour, true},
		{"the clock stepped back a few seconds", time.Hour + 5*time.Second, true},
		{"a clearly longer validity", 2 * time.Hour, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := endsInAnHour(now.Add(c.left), now); got != c.want {
				t.Errorf("endsInAnHour with %s left = %t, want %t", c.left, got, c.want)
			}
		})
	}
}

func (e *commandEnv) newCommand(hostID uuid.UUID) string {
	e.t.Helper()
	c := decode[gen.HostCommand](e.t, e.do(http.MethodPost, "/hosts/"+hostID.String()+"/command", nil), http.StatusCreated)
	if !strings.HasPrefix(c.Command, "curl -fsSL "+e.url+"/v1/host-install | sudo sh -s -- --token wke_") || !endsInAnHour(c.ExpiresAt, time.Now()) {
		e.t.Fatalf("command = %+v", c)
	}
	_, tok, _ := strings.Cut(c.Command, "--token ")
	return tok
}

// enroll exchanges the token of a command, as the program on the machine does.
func (e *commandEnv) enroll(commandToken string) (hostservice.Config, error) {
	install := hostservice.Install{Root: e.t.TempDir(), Systemctl: func(context.Context, ...string) error { return nil }}
	if err := install.Enroll(e.t.Context(), e.url, commandToken); err != nil {
		return hostservice.Config{}, err
	}
	return install.Load()
}

// serve runs the service of a host until the test ends and returns what Run returned.
func (e *commandEnv) serve(cfg hostservice.Config, machine *setuptest.Host) <-chan error {
	ctx, cancel := context.WithCancel(e.t.Context())
	done := make(chan error, 1)
	finished := make(chan struct{})
	remote := hoststest.New(nil)
	remote.Handle(machine.Answer)
	s := &hostservice.Service{
		Server: cfg.Server, Token: cfg.Token, Version: "1.2.3", Program: "/opt/windkraft-host/1.2.3/windkraft-runner",
		Log: slog.New(slog.DiscardHandler), Remote: remote,
	}
	go func() { done <- s.Run(ctx); close(finished) }()
	e.t.Cleanup(func() { cancel(); <-finished })
	return done
}

// connect adds a host, runs its command on the machine and waits until the service is connected.
func (e *commandEnv) connect(name string, machine *setuptest.Host) uuid.UUID {
	e.t.Helper()
	id := e.addHost(name).Id
	e.connectHost(id, machine)
	return id
}

// connectHost is connect for a host that exists.
func (e *commandEnv) connectHost(id uuid.UUID, machine *setuptest.Host) {
	e.t.Helper()
	cfg, err := e.enroll(e.newCommand(id))
	if err != nil {
		e.t.Fatal(err)
	}
	e.serve(cfg, machine)
	e.until(id, "connected", func(h gen.Host) bool { return h.Connected })
}

func (e *commandEnv) host(id uuid.UUID) gen.Host {
	e.t.Helper()
	return decode[gen.Host](e.t, e.do(http.MethodGet, "/hosts/"+id.String(), nil), http.StatusOK)
}

func (e *commandEnv) until(id uuid.UUID, what string, ok func(gen.Host) bool) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		h := e.host(id)
		if ok(h) {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("the host never is %s: %+v\n%s", what, h, e.logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func logSteps(t *testing.T, op gen.HostOperation) {
	t.Helper()
	for _, s := range op.Steps {
		t.Logf("%s %s %s", s.Key, s.State, s.Message)
	}
}

func TestCommandHostConnectsAndIsChecked(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	sub := e.bus.Subscribe(t.Context())
	created := e.addHost("pc")
	if created.Connected || created.LastSeenAt != nil {
		t.Fatalf("host = %+v", created)
	}
	expectProblem(t, e.do(http.MethodPost, "/hosts/"+created.Id.String()+"/operations", map[string]any{"kind": "check"}), http.StatusConflict, gen.Conflict)

	// A new command ends the one before.
	old := e.newCommand(created.Id)
	tok := e.newCommand(created.Id)
	if _, err := e.enroll(old); err == nil {
		t.Fatal("a replaced token was taken")
	}
	cfg, err := e.enroll(tok)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.enroll(tok); err == nil || strings.Contains(err.Error(), tok) {
		t.Fatalf("a used token: %v", err)
	}
	if strings.Contains(e.logs.String(), tok) || strings.Contains(e.logs.String(), cfg.Token) {
		t.Error("a token is in the log")
	}

	done := e.serve(cfg, setuptest.New())
	e.until(created.Id, "connected", func(h gen.Host) bool { return h.Connected && h.ServiceVersion != nil && *h.ServiceVersion == "1.2.3" })
	started := decode[gen.HostOperation](t, e.do(http.MethodPost, "/hosts/"+created.Id.String()+"/operations", map[string]any{"kind": "check"}), http.StatusAccepted)
	if started.State != gen.HostOperationStateRunning || started.StartedBy == nil || *started.StartedBy != e.user.ID {
		t.Errorf("started = %+v", started)
	}
	op := e.waitOperation(created.Id, started.Id)
	if op.State != gen.HostOperationStateSucceeded || len(op.Steps) < 7 || op.Steps[0].Key != "connect" || op.Steps[1].Key != "host-service" {
		logSteps(t, op)
		t.Fatalf("check = %s", op.State)
	}
	sawHostEvent := false
	for len(sub) > 0 {
		if ev := <-sub; ev.Kind == "host" && ev.ID == created.Id {
			sawHostEvent = true
		}
	}
	if !sawHostEvent {
		t.Error("no host event")
	}

	// Deleting the host ends the service for good.
	if rec := e.do(http.MethodDelete, "/hosts/"+created.Id.String(), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", rec.Code)
	}
	select {
	case err := <-done:
		if !errors.Is(err, hostservice.ErrDeleted) {
			t.Errorf("Run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the service goes on after the host was deleted")
	}
}

func TestEnrollmentEndsAndTwoRequestsGetOneHost(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	created := e.addHost("pc")
	tok := e.newCommand(created.Id)
	e.exec(`UPDATE host_enrollments SET expires_at = now() - interval '1 second'`)
	if _, err := e.enroll(tok); err == nil {
		t.Fatal("an ended token was taken")
	}

	tok = e.newCommand(created.Id)
	results := make(chan int, 2)
	for range 2 {
		go func() {
			req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, e.url+"/v1/host-enrollments", bytes.NewReader(nil))
			req.Header.Set("Authorization", "Bearer "+tok)
			resp, err := e.client.Do(req)
			if err != nil {
				results <- 0
				return
			}
			_ = resp.Body.Close()
			results <- resp.StatusCode
		}()
	}
	a, b := <-results, <-results
	if a+b != http.StatusCreated+http.StatusUnauthorized {
		t.Errorf("statuses = %d and %d", a, b)
	}

	// The script holds the address of the server and no token.
	rec := e.do(http.MethodGet, "/host-install", nil)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "SERVER='"+e.url+"'") && !strings.Contains(body, "SERVER="+e.url) || strings.Contains(body, "@@") || strings.Contains(body, "wke_") && strings.Contains(body, tok) {
		t.Errorf("script: %d %.600s", rec.Code, body)
	}
}

func TestACommandHostIsSetUpUpdatedAndRemoved(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	machine := setuptest.New()
	checks := make(chan runner.PluginCheck, 2)
	machine.PluginCheck = func(data []byte) hoststest.Answer {
		var c runner.PluginCheck
		if err := json.Unmarshal(data, &c); err != nil {
			return hoststest.Answer{Code: 1}
		}
		checks <- c
		return hoststest.Answer{Out: "{}"}
	}
	e.api.Hosts().SetLoginStore(commandStore{})
	id := e.connect("pc", machine)

	run := func(body map[string]any) {
		t.Helper()
		started := decode[gen.HostOperation](t, e.do(http.MethodPost, "/hosts/"+id.String()+"/operations", body), http.StatusAccepted)
		op := e.waitOperation(id, started.Id)
		if op.State != gen.HostOperationStateSucceeded {
			logSteps(t, op)
			t.Fatalf("%v = %s", body["kind"], op.State)
		}
	}
	run(map[string]any{"kind": "setup", "setup": setupBody()})
	h := e.host(id)
	if h.RunnerId == nil {
		t.Fatal("the set-up registered no runner")
	}
	for _, name := range []string{"claude-a", "claude-b"} {
		decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody(name, "anthropic", "subscription", 20)), http.StatusCreated)
		decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, "/provider-accounts/"+name+"/runners/"+h.RunnerId.String(), nil), http.StatusOK)
	}
	for _, kind := range []string{"check", "update"} {
		run(map[string]any{"kind": kind})
		select {
		case c := <-checks:
			if c.Prepare != (kind == "update") || len(c.Required) != 1 || c.Required[0] != "one@skills" || len(c.Accounts) != 1 || c.Accounts[0].Login != "claude-b" {
				t.Fatalf("%s inventory: %+v", kind, c)
			}
		default:
			t.Fatalf("missing inventory on %s", kind)
		}
	}
	run(map[string]any{"kind": "remove"})
	for _, c := range handlerCanaries {
		if strings.Contains(e.logs.String(), c) {
			t.Errorf("a secret of the form is in the log: %s", c)
		}
	}
}

type commandStore struct{}

func (commandStore) Load(context.Context) (runnerlogin.Login, error) {
	return runnerlogin.Login{Version: 1, Plugins: []gen.HostSetupPlugin{{Marketplace: "acme/skills", Plugin: "one@skills"}}}, nil
}

func TestEnrollmentRateLimit(t *testing.T) {
	t.Parallel()
	clock := newClock()
	limit := auth.NewLimiter(1, time.Second, clock.Now)
	e := newEnvOptions(t, nil, clock.Now, nil, nil,
		httpserver.WithHostsKey(bytes.Repeat([]byte{9}, 32)), httpserver.WithEnrollLimit(limit, ""))
	const path = "/host-enrollments"
	expectProblem(t, e.do(http.MethodPost, path, nil), http.StatusUnauthorized, gen.Unauthenticated)
	rec := e.do(http.MethodPost, path, nil)
	expectProblem(t, rec, http.StatusTooManyRequests, gen.RateLimited)
	if got := rec.Header().Get("Retry-After"); got != "2" {
		t.Errorf("Retry-After = %q, want 2", got)
	}
	clock.Advance(time.Second)
	expectProblem(t, e.do(http.MethodPost, path, nil), http.StatusUnauthorized, gen.Unauthenticated)
}
