// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// TestTheStoredLoginReachesTheHosts stores a login, sets a host up without one, then changes, clears
// and deletes it: the server, its database and the service of the host are real, its machine is one in memory.
func TestTheStoredLoginReachesTheHosts(t *testing.T) {
	w := newWorld(t, 1)
	w.serveHosts("0.7.1")
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	host, err := c.CreateHost(ctx, gen.HostCreate{Name: "build-01"})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	fake := setuptest.New()
	machine := hoststest.New(nil)
	machine.Handle(fake.Answer)
	w.connectHost(c, host.Id, machine)
	// The setup ends only with a connected runner, and the machine in memory runs no program.
	w.connectRunnerOf(fake)

	read := func() gen.Host {
		t.Helper()
		h, err := c.GetHost(ctx, host.Id)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	wait := func(op gen.HostOperation) gen.HostOperation {
		t.Helper()
		done, err := c.WaitHostOperation(ctx, host.Id, op.Id, 20*time.Millisecond, nil)
		if err != nil {
			t.Fatalf("WaitHostOperation: %v", err)
		}
		return done
	}
	start := func(in gen.HostOperationStart) gen.HostOperation {
		t.Helper()
		op, err := c.StartHostOperation(ctx, host.Id, in)
		if err != nil {
			t.Fatalf("StartHostOperation: %v", err)
		}
		return wait(op)
	}
	start(gen.HostOperationStart{Kind: gen.HostOperationKindCheck})
	if h := read(); h.LoginState != gen.HostLoginStateNone || h.HasLogin != nil && *h.HasLogin {
		t.Fatalf("a new host = %s, %v", h.LoginState, h.HasLogin)
	}
	// Nothing is written to a host before a setup.
	if _, err := c.StartHostOperation(ctx, host.Id, gen.HostOperationStart{Kind: gen.HostOperationKindLogins}); err == nil {
		t.Error("logins started on a host without a setup")
	}

	const token, next = "ghp_CANARY_E2E_FIRST_1", "ghp_CANARY_E2E_NEXT_2" //nolint:gosec // Canaries, not credentials.
	name, email, first := "Build Bot", "bot@example.com", token
	source := gen.Generate
	if _, err := c.UpdateRunnerLogin(ctx, gen.RunnerLoginUpdate{GitName: &name, GitEmail: &email, GhToken: &first, SigningKeySource: &source}); err != nil {
		t.Fatalf("UpdateRunnerLogin: %v", err)
	}
	no := false
	setup := start(gen.HostOperationStart{Kind: gen.HostOperationKindSetup, Setup: &gen.HostSetup{Agents: &gen.HostSetupAgents{Claude: &no}}})
	if setup.State != gen.HostOperationStateSucceeded {
		t.Fatalf("setup = %+v", setup.Steps)
	}
	if h := read(); h.LoginState != gen.HostLoginStateCurrent || h.HasLogin == nil || !*h.HasLogin {
		t.Fatalf("after the setup: %s, %v", h.LoginState, h.HasLogin)
	}

	// A replaced token reaches the host by itself.
	second := next
	if _, err := c.UpdateRunnerLogin(ctx, gen.RunnerLoginUpdate{GhToken: &second}); err != nil {
		t.Fatal(err)
	}
	op := read().LastOperation
	if op == nil || op.Kind != gen.HostOperationKindLogins {
		t.Fatalf("last operation = %+v", op)
	}
	if done := wait(*op); done.State != gen.HostOperationStateSucceeded {
		t.Fatalf("logins = %+v", done.Steps)
	}
	if got := fake.Content("/var/lib/windkraft/.config/gh/hosts.yml"); !strings.Contains(got, next) {
		t.Error("the host does not have the new token")
	}

	if err := c.DeleteRunnerLogin(ctx); err != nil {
		t.Fatal(err)
	}
	if h := read(); h.LoginState != gen.HostLoginStateCurrent || h.LastOperation.Id != op.Id || !fake.Exists("/var/lib/windkraft/.config/gh/hosts.yml") {
		t.Errorf("a delete touched the host: %s", h.LoginState)
	}

	// No answer and no log line holds a value.
	login, err := c.GetRunnerLogin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for what, v := range map[string]any{"the store": login, "the host": read(), "the logs": w.logs.String()} {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{token, next, "PRIVATE KEY"} {
			if strings.Contains(string(data), s) {
				t.Errorf("%s holds a stored value", what)
			}
		}
	}
}

// TestAChangeOfTheLoginStartsOnTheHostsThatHoldOne changes the store with hosts in every state: only
// the hosts windkraft wrote a login to, and that are free, get the operation.
func TestAChangeOfTheLoginStartsOnTheHostsThatHoldOne(t *testing.T) {
	w := newWorld(t, 1)
	w.serveHosts("0.7.1")
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	ids := map[string]gen.Host{}
	for _, name := range []string{"never", "holds", "busy"} {
		h, err := c.CreateHost(t.Context(), gen.HostCreate{Name: name})
		if err != nil {
			t.Fatalf("CreateHost: %v", err)
		}
		w.connectHost(c, h.Id, hoststest.New(nil))
		ids[name] = h
	}
	w.exec(`UPDATE hosts SET login_version = 0 WHERE name IN ('holds', 'busy')`)
	w.exec(`INSERT INTO host_operations (host_id, kind) VALUES ($1, 'check')`, ids["busy"].Id)

	name := "Build Bot"
	if _, err := c.UpdateRunnerLogin(t.Context(), gen.RunnerLoginUpdate{GitName: &name}); err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]struct {
		state gen.HostLoginState
		kind  gen.HostOperationKind
	}{
		"never": {gen.HostLoginStateNone, ""},
		"holds": {gen.HostLoginStateOutdated, gen.HostOperationKindLogins},
		"busy":  {gen.HostLoginStateOutdated, gen.HostOperationKindCheck},
	} {
		got, err := c.GetHost(t.Context(), ids[host].Id)
		if err != nil {
			t.Fatal(err)
		}
		var kind gen.HostOperationKind
		if got.LastOperation != nil {
			kind = got.LastOperation.Kind
		}
		if got.LoginState != want.state || kind != want.kind {
			t.Errorf("%s: %s with %q, want %s with %q", host, got.LoginState, kind, want.state, want.kind)
		}
	}
}

// connectRunnerOf stands in for the runner program of a machine in memory: as soon as a setup has
// written its token there, it connects with it and says hello, until the test ends.
func (w *world) connectRunnerOf(machine *setuptest.Host) {
	w.t.Helper()
	ctx, cancel := context.WithCancel(w.t.Context())
	done := make(chan struct{})
	w.t.Cleanup(func() { cancel(); <-done })
	go func() {
		defer close(done)
		var token string
		for token == "" {
			select {
			case <-ctx.Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
			token = strings.TrimSpace(machine.Content("/etc/windkraft-runner/token"))
		}
		ws, resp, err := websocket.Dial(ctx, "ws://"+w.addr+"/v1/runner/connect",
			&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err != nil {
			w.t.Errorf("connect the runner: %v", err)
			return
		}
		defer func() { _ = ws.CloseNow() }()
		hello, err := wire.Marshal(wire.Hello{Type: wire.TypeHello, Protocol: wire.Protocol, Version: w.version})
		if err == nil {
			err = ws.Write(ctx, websocket.MessageText, hello)
		}
		if err != nil {
			w.t.Errorf("say hello: %v", err)
			return
		}
		for {
			if _, _, err := ws.Read(ctx); err != nil {
				return
			}
		}
	}()
}
