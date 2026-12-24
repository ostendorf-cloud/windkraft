// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// environment is what a run of one login of Claude Code gets, on a host whose runner holds a
// service token and a key.
func environment(t *testing.T, r *Runner, login string) []string {
	t.Helper()
	a, err := r.adapterFor(gen.Claude, login)
	if err != nil {
		t.Fatal(err)
	}
	base := []string{"PATH=/bin", "CLAUDE_CODE_OAUTH_TOKEN=token", "ANTHROPIC_API_KEY=key", "ANTHROPIC_BASE_URL=https://proxy.example", "NAMED=1"}
	allow := envAllow{own: a.EnvVars(), extra: []string{"ANTHROPIC_API_KEY", "NAMED"}}
	return loginEnv(a, agentEnv(base, allow, workspace.Prepared{}, "", "", uuid.Nil))
}

func TestARunSeesTheLoginOfItsAccountOnly(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	r := newWithoutBox(t, Options{Home: home, Adapters: []agent.Adapter{agent.Claude{Binary: "claude"}, agent.Antigravity{Binary: "agy"}}})

	own := environment(t, r, "")
	if !slices.Contains(own, "CLAUDE_CODE_OAUTH_TOKEN=token") || !slices.Contains(own, "ANTHROPIC_API_KEY=key") {
		t.Errorf("the default login keeps the variables of the host: %v", own)
	}
	if slices.ContainsFunc(own, func(kv string) bool { return strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") }) {
		t.Errorf("the default login gets no directory: %v", own)
	}

	for _, login := range []string{"work-2", "work-3"} {
		env := environment(t, r, login)
		dir := "CLAUDE_CONFIG_DIR=" + filepath.Join(home, ".windkraft-accounts", "claude", login)
		if !slices.Contains(env, dir) || !slices.Contains(env, "ANTHROPIC_BASE_URL=https://proxy.example") || !slices.Contains(env, "NAMED=1") {
			t.Errorf("%s: %v", login, env)
		}
		for _, kv := range env {
			if strings.HasPrefix(kv, "CLAUDE_CODE_OAUTH_TOKEN=") || strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") {
				t.Errorf("%s: %s reached a further account, although the settings name the key", login, kv)
			}
		}
	}

	if _, err := r.adapterFor(gen.Antigravity, "work-2"); err == nil {
		t.Error("a program with one login took a further account")
	}
	if _, err := r.adapterFor(gen.Claude, "../x"); err == nil {
		t.Error("a path was taken as an account")
	}
}

func TestTheRunnerAnnouncesThatItKnowsAccounts(t *testing.T) {
	t.Parallel()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := newWithoutBox(t, Options{Workspace: ws, Home: t.TempDir()}).buildHello(context.Background())
	if !slices.Contains(h.Features, wire.FeatureAccounts) {
		t.Errorf("features = %v", h.Features)
	}
}

// Without a list the feature alone says that the runner serves every repository.
func TestTheRunnerReportsItsListOfRepositories(t *testing.T) {
	t.Parallel()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range [][]string{nil, {"example", "example/shop"}} {
		h := newWithoutBox(t, Options{Workspace: ws, Home: t.TempDir(), Policy: wire.Policy{Repositories: list}}).buildHello(context.Background())
		if !slices.Contains(h.Features, wire.FeatureRepositories) || !slices.Equal(h.AllowedRepositories, list) {
			t.Errorf("list %v: features %v, repositories %v", list, h.Features, h.AllowedRepositories)
		}
	}
}

func TestAWarningOfALoginDirectoryIsLoggedOnceUntilItChanges(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	logs := &bytes.Buffer{}
	r := newWithoutBox(t, Options{Home: home, Adapters: []agent.Adapter{agent.Claude{Binary: "claude"}}, Logger: slog.New(slog.NewTextHandler(logs, nil))})
	own := filepath.Join(home, ".claude")
	if err := os.MkdirAll(own, 0o700); err != nil {
		t.Fatal(err)
	}
	read := func() int {
		t.Helper()
		if _, err := r.adapterFor(gen.Claude, "work-2"); err != nil {
			t.Fatal(err)
		}
		return strings.Count(logs.String(), "the login directory of an account")
	}
	read()
	// A real file stands where the link to the shared one belongs.
	for _, dir := range []string{own, filepath.Join(home, ".windkraft-accounts", "claude", "work-2")} {
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	first := read()
	if first == 0 {
		t.Fatalf("no warning: %s", logs)
	}
	if again := read(); again != first {
		t.Fatalf("the warning repeated: %d, then %d", first, again)
	}
}
