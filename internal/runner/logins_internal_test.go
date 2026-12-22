// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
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
	r := New(Options{Home: home, Adapters: []agent.Adapter{agent.Claude{Binary: "claude"}, agent.Antigravity{Binary: "agy"}}})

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
	h := New(Options{Workspace: ws, Home: t.TempDir()}).buildHello(context.Background())
	if !slices.Contains(h.Features, wire.FeatureAccounts) {
		t.Errorf("features = %v", h.Features)
	}
}
