// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/hostservice"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

// commandEnv is a server with hosts, a runner hub and an address a service can connect to.
type commandEnv struct {
	*env
	url    string
	client *http.Client
}

func newCommandEnv(t *testing.T) *commandEnv {
	t.Helper()
	e := newHostsEnv(t)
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
	e.api.Hosts().SetHub(hub)
	e.api.Hosts().SetCommand("1.2.3", srv.URL)
	hub.SetHosts(e.api.Hosts())
	return &commandEnv{env: e, url: srv.URL, client: srv.Client()}
}

// fakeRemote runs the commands of the service on a host in memory.
type fakeRemote struct{ host *setuptest.Host }

func (f fakeRemote) Run(ctx context.Context, command string, stdin []byte) (ops.Result, error) {
	if ctx.Err() != nil {
		return ops.Result{}, ctx.Err()
	}
	a := f.host.Answer(command, stdin)
	return ops.Result{Stdout: a.Out, ExitCode: a.Code}, nil
}

func (f fakeRemote) Sudo(ctx context.Context, command string, stdin []byte) (ops.Result, error) {
	return f.Run(ctx, command, stdin)
}
func (fakeRemote) Root() bool   { return true }
func (fakeRemote) Close() error { return nil }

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
	s := &hostservice.Service{
		Server: cfg.Server, Token: cfg.Token, Version: "1.2.3", Program: "/opt/windkraft-host/1.2.3/windkraft-runner",
		Log: slog.New(slog.DiscardHandler), Remote: fakeRemote{machine},
	}
	go func() { done <- s.Run(ctx); close(finished) }()
	e.t.Cleanup(func() { cancel(); <-finished })
	return done
}

func (e *commandEnv) host(id uuid.UUID) gen.Host {
	e.t.Helper()
	return decode[gen.Host](e.t, e.do(http.MethodGet, "/hosts/"+id.String(), nil), http.StatusOK)
}

func (e *commandEnv) until(id uuid.UUID, what string, ok func(gen.Host) bool) gen.Host {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		h := e.host(id)
		if ok(h) {
			return h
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
	created := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", map[string]any{"name": "pc", "connection": "command"}), http.StatusCreated)
	if created.Connection != gen.HostConnectionCommand || created.Connected || created.Address != nil || created.Port != nil || created.LoginUser != nil || created.PublicKey != nil {
		t.Fatalf("host = %+v", created)
	}
	// SSH fields do not fit the command, and it has no host key.
	expectProblem(t, e.do(http.MethodPost, "/hosts", map[string]any{"name": "x", "connection": "command", "address": "a.example.com"}), http.StatusBadRequest, gen.ValidationFailed)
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
	op := e.waitOperation(created.Id, started.Id)
	if op.State != gen.HostOperationStateSucceeded || len(op.Steps) < 7 || op.Steps[0].Key != "connect" || op.Steps[1].Key != "host-service" {
		logSteps(t, op)
		t.Fatalf("check = %s", op.State)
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
	created := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", map[string]any{"name": "pc", "connection": "command"}), http.StatusCreated)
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

func TestAnSSHHostMovesToTheCommand(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	created := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", hostBody("build", "build.example.com", 22)), http.StatusCreated)
	// The key of windkraft, and the same key with the comment of a person.
	own := strings.TrimSpace(*created.PublicKey)
	mine := strings.TrimSuffix(own, " windkraft") + " me@laptop"
	machine := setuptest.New()
	machine.Keys["/root/.ssh/authorized_keys"] = own + "\nssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIjr9ogyHEp3hBz4Ha2Nxbn9mzVvbWVkXbmiZZXpGyLa other\n" + mine + "\n"
	e.exec(`INSERT INTO host_operations (id, host_id, kind, state, steps, started_at, ended_at)
		VALUES (uuidv7(), $1, 'check', 'failed', '[{"key":"connect","state":"failed","message":"dial build.example.com"}]', now(), now())`, created.Id)

	cfg, err := e.enroll(e.newCommand(created.Id))
	if err != nil {
		t.Fatal(err)
	}
	e.serve(cfg, machine)
	moved := e.until(created.Id, "moved", func(h gen.Host) bool {
		return h.Connection == gen.HostConnectionCommand && h.LastOperation != nil && h.LastOperation.State == gen.HostOperationStateSucceeded
	})
	if moved.Address != nil || moved.PublicKey != nil || moved.LastOperation.Kind != gen.HostOperationKindMove {
		t.Errorf("host = %+v", moved)
	}
	keys := machine.Keys["/root/.ssh/authorized_keys"]
	if strings.Contains(keys, own+"\n") || !strings.Contains(keys, mine) || !strings.Contains(keys, " other\n") {
		t.Errorf("authorized_keys = %q", keys)
	}
	var left int
	if err := e.pool.QueryRow(t.Context(), `SELECT num_nonnulls(address, port, login_user, public_key, private_key_ciphertext, key_version, host_key, pending_host_key)
		+ (SELECT count(*) FROM host_operations WHERE steps::text LIKE '%build.example.com%') FROM hosts WHERE id = $1`, created.Id).Scan(&left); err != nil || left != 0 {
		t.Errorf("SSH data left: %d, %v", left, err)
	}
}

func TestAMoveFromTheWrongMachineChangesNothing(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	created := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", hostBody("build", "build.example.com", 22)), http.StatusCreated)
	runner := uuid.New()
	e.exec(`INSERT INTO runners (id, name, enabled, token_hash) VALUES ($1, 'build', true, sha256('runner of the host'))`, runner)
	e.exec(`UPDATE hosts SET runner_id = $2 WHERE id = $1`, created.Id, runner)
	machine := setuptest.New()
	machine.Keys["/root/.ssh/authorized_keys"] = *created.PublicKey + "\n"

	cfg, err := e.enroll(e.newCommand(created.Id))
	if err != nil {
		t.Fatal(err)
	}
	done := e.serve(cfg, machine)
	h := e.until(created.Id, "checked", func(h gen.Host) bool {
		return h.LastOperation != nil && h.LastOperation.State == gen.HostOperationStateFailed
	})
	if h.Connection != gen.HostConnectionSsh || h.Address == nil || machine.Keys["/root/.ssh/authorized_keys"] != *created.PublicKey+"\n" {
		t.Errorf("host = %+v, keys = %q", h, machine.Keys)
	}
	select {
	case err := <-done:
		if !errors.Is(err, hostservice.ErrDeleted) {
			t.Errorf("Run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the token of the other machine stays valid")
	}
}

func TestACommandHostIsSetUpUpdatedAndRemoved(t *testing.T) {
	t.Parallel()
	e := newCommandEnv(t)
	created := decode[gen.Host](t, e.do(http.MethodPost, "/hosts", map[string]any{"name": "pc", "connection": "command"}), http.StatusCreated)
	cfg, err := e.enroll(e.newCommand(created.Id))
	if err != nil {
		t.Fatal(err)
	}
	machine := setuptest.New()
	e.serve(cfg, machine)
	e.until(created.Id, "connected", func(h gen.Host) bool { return h.Connected })

	run := func(body map[string]any) {
		t.Helper()
		started := decode[gen.HostOperation](t, e.do(http.MethodPost, "/hosts/"+created.Id.String()+"/operations", body), http.StatusAccepted)
		op := e.waitOperation(created.Id, started.Id)
		if op.State != gen.HostOperationStateSucceeded {
			logSteps(t, op)
			t.Fatalf("%v = %s", body["kind"], op.State)
		}
	}
	run(map[string]any{"kind": "setup", "setup": setupBody()})
	h := e.host(created.Id)
	if h.RunnerId == nil {
		t.Fatal("the set-up registered no runner")
	}
	// The SSH settings and the keys of a machine that is reached over no SSH key of windkraft.
	run(map[string]any{"kind": "update"})
	run(map[string]any{"kind": "remove"})
	for _, c := range handlerCanaries {
		if strings.Contains(e.logs.String(), c) {
			t.Errorf("a secret of the form is in the log: %s", c)
		}
	}
}
