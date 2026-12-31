// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/accounts"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// PluginCheck runs inside the runner service environment. Only a drained
// update may prepare accounts. Check uses a disposable view instead.
type PluginCheck struct {
	Programs []gen.AgentType
	Accounts []wire.AccountRef
	Required []string
	Prepare  bool
}

// PluginReport keeps warnings visible when another account fails.
type PluginReport struct {
	Warnings, Problems []string
}

// Run inspects installed programs and their assigned accounts.
func (c PluginCheck) Run(ctx context.Context, home string) PluginReport {
	var report PluginReport
	for _, program := range c.Programs {
		var a agent.Adapter
		switch program {
		case gen.Claude:
			a = agent.Claude{Binary: "claude"}
		case gen.Codex:
			a = agent.Codex{Binary: "codex"}
		case gen.Antigravity:
			a = agent.Antigravity{Binary: "agy"}
		case gen.Opencode:
			continue
		default:
			report.Problems = append(report.Problems, "unknown plugin program")
			continue
		}
		report.inspect(ctx, a, home, "", c)
		for _, ref := range c.Accounts {
			if ref.AgentType == program {
				report.inspect(ctx, a, home, ref.Login, c)
			}
		}
	}
	return report
}

func (r *PluginReport) inspect(ctx context.Context, a agent.Adapter, home, login string, c PluginCheck) {
	tree := plugins.ClaudeTree{RecordDir: filepath.Join(home, ".claude", "plugins")}
	label := string(a.Type())
	if login != "" {
		label += " account " + login
		multi, ok := a.(agent.MultiAccount)
		if !ok || !wire.ValidLogin(login) {
			r.Problems = append(r.Problems, "invalid plugin account")
			return
		}
		if c.Prepare && a.Type() == gen.Codex {
			if _, _, err := accounts.Prepare(home, a.Type(), login, ""); err != nil {
				r.Problems = append(r.Problems, label+" cannot prepare plugins: "+err.Error())
				return
			}
		}
		view, err := os.MkdirTemp("", "plugin-check-")
		if err != nil {
			r.Problems = append(r.Problems, label+" cannot create the temporary directory")
			return
		}
		defer func() {
			if err := os.RemoveAll(view); err != nil {
				r.Warnings = append(r.Warnings, label+" could not remove the temporary plugin directory")
			}
		}()
		warnings, err := accounts.PluginView(home, a.Type(), login, view)
		for _, warning := range warnings {
			r.Warnings = append(r.Warnings, label+": "+warning)
		}
		if err != nil {
			r.Problems = append(r.Problems, label+" cannot inspect plugins: "+err.Error())
			return
		}
		tree.RecordDir = filepath.Join(view, "plugins")
		a = multi.ForLogin(view)
	}
	env := loginEnv(a, statusEnv(os.Environ(), envAllow{own: a.EnvVars()}))
	loaded, err := plugins.InventoryIn(ctx, checks.WithEnvironment(home, time.Minute, env), string(a.Type()), a.Program(), "", tree)
	if err != nil {
		// The program may include credentials in its diagnostics.
		r.Problems = append(r.Problems, label+" cannot list plugins")
		return
	}
	for _, id := range plugins.Missing(c.Required, loaded) {
		r.Problems = append(r.Problems, fmt.Sprintf("%s requires %s. The plugin is missing or disabled.", label, id))
	}
}
