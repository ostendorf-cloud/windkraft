// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

package hostsetup

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/accounts"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin"
)

type connectedRegistrar struct{ ops.Registrar }

func (r connectedRegistrar) Connection(ctx context.Context, id uuid.UUID) (ops.RunnerConnection, error) {
	enabled, err := r.Enabled(ctx, id)
	return ops.RunnerConnection{Connected: enabled}, err
}

func TestManagedPluginRecovery(t *testing.T) {
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dbtest.NewMigrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	h := hosts.NewHandlers(pool, events.NewMemory(), slog.New(slog.DiscardHandler), make([]byte, 32))
	created, err := h.CreateHost(ctx, gen.CreateHostRequestObject{Body: &gen.HostCreate{Name: "local"}})
	if err != nil {
		t.Fatal(err)
	}
	id := created.(gen.CreateHost201JSONResponse).Id
	manager, err := setup.New(setup.Options{Version: "1.2.3", ServerURL: "https://example.org", SelfProgram: "/opt/windkraft-host/current/windkraft-runner", Registrar: connectedRegistrar{h.Registrar()}})
	if err != nil {
		t.Fatal(err)
	}
	machine := setuptest.New()
	remote := hoststest.New(nil)
	remote.Handle(machine.Answer)
	target := ops.Target{Prove: remote.Prove}
	run := func(steps []ops.Step, err error) gen.HostOperation {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var result gen.HostOperation
		ok := ops.Run(ctx, steps, &ops.Session{Remote: remote}, time.Now, func(update []gen.HostStep) { result.Steps = update })
		result.State = gen.HostOperationStateFailed
		if ok {
			result.State = gen.HostOperationStateSucceeded
		}
		return result
	}
	form := gen.HostSetup{RunnerName: new("local"), Agents: &gen.HostSetupAgents{Claude: new(false), Codex: new(true)}}
	store := runnerlogin.NewHandlers(pool, make([]byte, 32))
	entries := []gen.HostSetupPlugin{{Marketplace: "acme/skills", Plugin: "one@skills"}}
	if _, err := store.UpdateRunnerLogin(ctx, gen.UpdateRunnerLoginRequestObject{Body: &gen.RunnerLoginUpdate{Plugins: &entries}}); err != nil {
		t.Fatal(err)
	}
	login, err := store.Load(ctx)
	if err != nil || len(login.Plugins) != 1 {
		t.Fatal("load plugins", err)
	}
	first := run(manager.Steps(target, id, form, ops.HostLogin{Login: login}))
	if first.State != gen.HostOperationStateSucceeded {
		t.Fatalf("setup: %+v", first.Steps)
	}
	if !machine.CodexPlugin {
		t.Fatal("setup did not install the stored plugin")
	}
	machine.CodexPlugin = false
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("PATH", home)
	script := `#!/bin/sh
if [ -f "$CODEX_HOME/plugins/one" ]; then
 echo '{"installed":[{"pluginId":"one@skills","enabled":true,"installed":true,"version":"local"}]}'
else
 echo '{"installed":[]}'
fi
`
	if err := os.WriteFile(filepath.Join(home, "codex"), []byte(script), 0o700); err != nil { //nolint:gosec // The local Codex fixture must be executable.
		t.Fatal(err)
	}
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(home, accounts.Dir, "codex", "work")
	personal := filepath.Join(dir, "plugins", "personal")
	write(personal)
	write(filepath.Join(dir, "plugins", "cache", "catalog"))
	write(filepath.Join(dir, "auth.json"))
	shared := filepath.Join(home, ".codex", "plugins", "one")
	machine.PluginCheck = func(data []byte) hoststest.Answer {
		var c runner.PluginCheck
		if err := json.Unmarshal(data, &c); err != nil {
			t.Fatal(err)
		}
		if machine.CodexPlugin && c.Prepare {
			write(shared)
		}
		out, err := json.Marshal(c.Run(ctx, home))
		if err != nil {
			t.Fatal(err)
		}
		return hoststest.Answer{Out: string(out)}
	}
	refs := []wire.AccountRef{{AgentType: gen.Codex, Login: "work"}, {AgentType: gen.Codex, Login: "new"}}
	check := func() gen.HostOperation {
		return run([]ops.Step{manager.PluginCheckStep(&hostwire.PluginPlan{Required: []string{login.Plugins[0].Plugin}, Accounts: refs})}, nil)
	}
	update := func() gen.HostOperation {
		return run(manager.UpdateSteps(target, id, nil, &hostwire.PluginPlan{Entries: login.Plugins, Accounts: refs}))
	}
	before := step(t, check(), "runner-check")
	if before.State != gen.HostStepStateFailed || !strings.Contains(before.Message, "codex requires one@skills") {
		t.Fatal(before)
	}
	for _, path := range []string{shared, filepath.Join(filepath.Dir(dir), "new")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("check changed", path)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "plugins", "one")); !os.IsNotExist(err) {
		t.Fatal("check installed a private plugin")
	}
	failed := update()
	result := step(t, failed, "runner-check")
	enabled, err := h.Registrar().Enabled(ctx, id)
	if err != nil || enabled || !machine.CodexPlugin || result.State != gen.HostStepStateFailed || !strings.Contains(result.Message, "warning: codex account work") || !strings.Contains(result.Message, "work requires one@skills") || !strings.Contains(result.Message, "Send login") {
		t.Fatal(result, enabled, err)
	}
	write(filepath.Join(dir, "plugins", "one"))
	repaired := update()
	if repaired.State != gen.HostOperationStateSucceeded || step(t, repaired, "enable").State != gen.HostStepStateSucceeded {
		t.Fatal(repaired.Steps)
	}
	after := step(t, check(), "runner-check")
	if after.State != gen.HostStepStateSucceeded || !strings.Contains(after.Message, "warning: codex account work") {
		t.Fatal(after)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(filepath.Dir(dir), "linked")); err != nil {
		t.Fatal(err)
	}
	refs = append(refs, wire.AccountRef{AgentType: gen.Codex, Login: "linked"})
	refused := step(t, check(), "runner-check")
	if refused.State != gen.HostStepStateFailed || !strings.Contains(refused.Message, "codex account linked cannot inspect plugins") {
		t.Fatal(refused)
	}
	if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
	for _, name := range []string{"plugins/personal", "plugins/cache/catalog", "auth.json"} {
		if data, err := fs.ReadFile(os.DirFS(dir), name); err != nil || string(data) != "keep" {
			t.Fatal(name, err)
		}
	}
}
