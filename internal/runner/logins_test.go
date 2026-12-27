// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestRunnerReportsEveryAccountTheServerNames(t *testing.T) {
	t.Parallel()
	// The default login is signed in, the one of a further account is not.
	program := filepath.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\ncase \"$1 $2\" in 'login status') [ -f \"$CODEX_HOME/auth.json\" ] || exit 1 ;; esac\nexit 0\n"
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil { //nolint:gosec // a test script
		t.Fatal(err)
	}
	home := t.TempDir()
	putFile(t, filepath.Join(home, ".codex/auth.json"), `{"tokens":{"id_token":"a.e30.c","refresh_token":"test","access_token":"synthetic"}}`)
	g := newRig(t, func(o *runner.Options) {
		o.Adapters = []agent.Adapter{agent.Codex{Binary: program}}
		o.Home = home
		o.SignInEnv = func() []string { return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home} }
	})
	g.start()
	g.srv.waitFor("the first status", func() bool { return len(g.srv.signInStatuses) >= 1 })
	g.srv.send(wire.Accounts{Type: wire.TypeAccounts, Accounts: []wire.AccountRef{{AgentType: gen.Codex, Login: "work-2"}}})
	states := func() []string {
		if len(g.srv.signInStatuses) == 0 {
			return nil
		}
		var out []string
		for _, s := range g.srv.signInStatuses[len(g.srv.signInStatuses)-1].Statuses {
			out = append(out, strings.TrimSpace(s.Login+" "+s.State))
		}
		slices.Sort(out)
		return out
	}
	g.srv.waitFor("a status of both", func() bool { return slices.Equal(states(), []string{"signed_in", "work-2 signed_out"}) })
	if _, err := os.Stat(filepath.Join(home, ".windkraft-accounts", "codex", "work-2")); err != nil {
		t.Errorf("the login directory: %v", err)
	}
}
