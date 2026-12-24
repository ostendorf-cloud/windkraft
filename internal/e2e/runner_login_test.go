// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
)

// TestTheStoredLoginReachesTheHosts stores a login, sets a host up without one, then changes, clears
// and deletes it: the server, its database and the SSH side are real, the host is one in memory.
func TestTheStoredLoginReachesTheHosts(t *testing.T) {
	w := newWorld(t, 1)
	w.stopServer()
	w.version = "0.7.1"
	w.startServer(w.addr)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	created, err := c.CreateHost(ctx, gen.HostCreate{Name: "build-01", Address: new("127.0.0.1"), LoginUser: new("root"), KeySource: new(gen.Generate)})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(*created.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	fake := setuptest.New()
	vm := hoststest.Start(t, pub, nil)
	vm.Handle(fake.Answer)
	host, err := c.ChangeHost(ctx, "build-01", func(u *gen.HostUpdate) error {
		u.Address, u.Port = &vm.Addr, &vm.Port
		return nil
	})
	if err != nil {
		t.Fatalf("ChangeHost: %v", err)
	}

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
	if _, err := c.ConfirmHostKey(ctx, host.Id, *read().PendingHostKeyFingerprint); err != nil {
		t.Fatal(err)
	}
	if h := read(); h.LoginState != gen.HostLoginStateNone || h.HasLogin != nil {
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
	setup := start(gen.HostOperationStart{Kind: gen.HostOperationKindSetup, Setup: &gen.HostSetup{Agents: gen.HostSetupAgents{Claude: &no}}})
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
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	ids := map[string]gen.Host{}
	for _, name := range []string{"never", "holds", "busy"} {
		h, err := c.CreateHost(t.Context(), gen.HostCreate{Name: name, Address: new("127.0.0.1"), LoginUser: new("root"), KeySource: new(gen.Generate)})
		if err != nil {
			t.Fatalf("CreateHost: %v", err)
		}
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
