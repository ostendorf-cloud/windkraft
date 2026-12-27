// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/accounts"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// furtherAccounts are the accounts with a login of their own, as the server
// last named them.
type furtherAccounts struct {
	mu   sync.Mutex
	list []wire.AccountRef
	// warned holds what was logged last for a login directory, by agent type and account.
	warned map[string]string
}

// newWarnings reports whether the warnings of a login directory differ from the ones of the last
// call. The runner reads the accounts at every heartbeat.
func (f *furtherAccounts) newWarnings(agentType gen.AgentType, login string, warnings []string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := string(agentType) + "/" + login
	text := strings.Join(warnings, "\n")
	if f.warned[key] == text {
		return false
	}
	if f.warned == nil {
		f.warned = map[string]string{}
	}
	f.warned[key] = text
	return text != ""
}

func (f *furtherAccounts) all() []wire.AccountRef {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.list)
}

// handleAccounts takes over the further accounts and reads their sign-in state
// when the list changed.
func (r *Runner) handleAccounts(f *wire.Accounts) {
	list := f.Valid()
	r.further.mu.Lock()
	changed := !slices.Equal(r.further.list, list)
	r.further.list = list
	r.further.mu.Unlock()
	if changed {
		r.checkSignIn()
	}
}

// adapterFor returns the adapter of one login of a program. The empty login is
// the default one. For another one the login directory is made ready first.
func (r *Runner) adapterFor(agentType gen.AgentType, login string) (agent.Adapter, error) {
	a, ok := r.adapters[agentType]
	if !ok {
		return nil, fmt.Errorf("agent type %s is not available on this runner", agentType)
	}
	if login == "" {
		return a, nil
	}
	multi, ok := a.(agent.MultiAccount)
	if !ok {
		return nil, fmt.Errorf("agent type %s has no further accounts", agentType)
	}
	if r.o.Home == "" {
		return nil, fmt.Errorf("the home directory of the runner user is not known")
	}
	workDir := ""
	if r.o.Workspace != nil {
		workDir = r.o.Workspace.Root()
	}
	dir, warnings, err := accounts.Prepare(r.o.Home, agentType, login, workDir)
	if err != nil {
		return nil, fmt.Errorf("prepare the login directory of the account %s: %w", login, err)
	}
	if r.further.newWarnings(agentType, login, warnings) {
		for _, w := range warnings {
			r.log.Warn("the login directory of an account", "agent_type", agentType, "account", login, "warning", w)
		}
	}
	return multi.ForLogin(dir), nil
}

// loginEnv makes an environment use the login of the adapter.
func loginEnv(a agent.Adapter, env []string) []string {
	if l, ok := a.(agent.LoginEnv); ok {
		return l.LoginEnv(env)
	}
	return env
}

// limits returns the limits the programs report: per agent type for the default
// logins, and one entry for each further account. A program or account that
// reads none is absent. The readings run at once, so a slow one delays the
// heartbeat no more than itself.
func (r *Runner) limits(ctx context.Context) (map[string][]wire.Limit, []wire.AccountLimits) {
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		byType  map[string][]wire.Limit
		further []wire.AccountLimits
	)
	for _, a := range r.o.Adapters {
		wg.Go(func() {
			if l := r.accountLimits(ctx, a); len(l) > 0 {
				mu.Lock()
				defer mu.Unlock()
				if byType == nil {
					byType = map[string][]wire.Limit{}
				}
				byType[string(a.Type())] = l
			}
		})
	}
	for _, ref := range r.further.all() {
		if a, ok := r.adapters[ref.AgentType]; !ok || a.Probe() != nil {
			continue
		}
		wg.Go(func() {
			a, err := r.adapterFor(ref.AgentType, ref.Login)
			if err != nil {
				return // The sign-in check reports it.
			}
			if l := r.accountLimits(ctx, a); len(l) > 0 {
				mu.Lock()
				defer mu.Unlock()
				further = append(further, wire.AccountLimits{Login: ref.Login, AgentType: ref.AgentType, Limits: l})
			}
		})
	}
	wg.Wait()
	return byType, further
}

// homeDir is the home of the user of the runner, or empty when it is not known.
func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

func (r *Runner) accountLimits(ctx context.Context, a agent.Adapter) []agent.Limit {
	if c, ok := a.(agent.Codex); ok {
		return c.LimitsWithHome(ctx, func() ([]string, func(), error) { return r.privateCodexHome(r.signInEnv(c), false) })
	}
	return a.Limits(ctx)
}
