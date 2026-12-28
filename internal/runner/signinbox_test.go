// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// statusProgram is a program that is signed in while the file login lies in its directory. body
// runs before the answer.
func statusProgram(t *testing.T, login, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\ncase \"$1\" in --version | app-server) exit 0 ;; esac\ndir=\"${CODEX_HOME:-$HOME/.codex}\"\n" + body + "\n[ -f \"$dir/" + login + "\" ]\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil { //nolint:gosec // a test script
		t.Fatal(err)
	}
	return path
}

func putFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// states starts the rig and returns the state of each login, "" for the default one.
func states(t *testing.T, g *rig, further ...string) map[string]string {
	t.Helper()
	g.start()
	if len(further) > 0 {
		var refs []wire.AccountRef
		for _, login := range further {
			refs = append(refs, wire.AccountRef{AgentType: gen.Codex, Login: login})
		}
		g.srv.waitFor("a status", func() bool { return len(g.srv.signInStatuses) > 0 })
		g.srv.send(wire.Accounts{Type: wire.TypeAccounts, Accounts: refs})
	}
	got := map[string]string{}
	g.srv.waitFor("the states", func() bool {
		for _, frame := range g.srv.signInStatuses {
			if len(frame.Statuses) == len(further)+1 {
				for _, e := range frame.Statuses {
					got[e.Login] = e.State
				}
				return true
			}
		}
		return false
	})
	return got
}

// noHomes fails when the home of a check is left.
func noHomes(t *testing.T, g *rig) {
	t.Helper()
	g.srv.waitFor("the end of the checks", func() bool {
		left, err := filepath.Glob(filepath.Join(g.ws.Root(), "sign-in", "*"))
		return err == nil && len(left) == 0
	})
}

func codexRig(t *testing.T, program string, opts ...rigOption) (*rig, string) {
	t.Helper()
	return boxedRig(t, append([]rigOption{func(o *runner.Options) {
		o.Adapters = []agent.Adapter{agent.Codex{Binary: program}}
	}}, opts...)...)
}

// The host has every login. Only the one that BoxFiles names reaches the box.
func TestTheSignInStateIsTheOneOfTheBox(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ login, want string }{
		"a login the box gets":  {"auth.json", agent.StateSignedIn},
		"a login the box lacks": {"auth-renamed.json", agent.StateSignedOut},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g, home := codexRig(t, statusProgram(t, c.login, ""))
			putFile(t, filepath.Join(home, ".codex", c.login), `{"OPENAI_API_KEY":"x"}`)
			putFile(t, filepath.Join(home, ".windkraft-accounts/codex/work-2", c.login), `{"OPENAI_API_KEY":"y"}`)
			got := states(t, g, "work-2")
			if got[""] != c.want || got["work-2"] != c.want {
				t.Errorf("states = %v, want %s for both", got, c.want)
			}
			noHomes(t, g)
		})
	}
}

func TestWithoutABoxTheSignInStateIsTheOneOfTheHost(t *testing.T) {
	t.Parallel()
	g, home := codexRig(t, statusProgram(t, "auth-renamed.json", ""), func(o *runner.Options) { o.Boundary, o.AllowWithoutBoundary = noBox{}, true })
	if err := os.Remove(filepath.Join(home, ".codex/auth.json")); err != nil {
		t.Fatal(err)
	}
	putFile(t, filepath.Join(home, ".codex", "auth-renamed.json"), `{}`)
	if got := states(t, g); got[""] != agent.StateSignedIn {
		t.Errorf("states = %v", got)
	}
}

func TestALoginTheStatusCommandRenewsReachesTheHost(t *testing.T) {
	caller := t.TempDir()
	t.Setenv("CODEX_HOME", caller)
	t.Setenv("CODEX_API_KEY", "synthetic")
	login := filepath.Join(caller, "auth.json")
	const original = `{"OPENAI_API_KEY":"caller"}`
	putFile(t, login, original)
	g, home := codexRig(t, statusProgram(t, "auth.json", `echo '{"OPENAI_API_KEY":"renewed"}' > "$dir/new" && mv "$dir/new" "$dir/auth.json"`))
	putFile(t, filepath.Join(home, ".codex/auth.json"), `{"OPENAI_API_KEY":"old"}`)
	if got := states(t, g); got[""] != agent.StateSignedIn {
		t.Fatalf("states = %v", got)
	}
	noHomes(t, g)
	data, err := os.ReadFile(filepath.Join(home, ".codex/auth.json")) //nolint:gosec // a file of the test
	if err != nil || string(data) != "{\"OPENAI_API_KEY\":\"renewed\"}\n" {
		t.Error("missing host renewal")
	}
	if data, err := os.ReadFile(login); err != nil || string(data) != original { //nolint:gosec // a file of the test
		t.Error("status check changed the caller's login")
	}
	for _, entry := range g.ws.BaseEnv() {
		if strings.HasPrefix(entry, "CODEX_HOME=") || strings.HasPrefix(entry, "CODEX_API_KEY=") {
			t.Error("workspace inherited a Codex override")
		}
	}
	noHomes(t, g)
}

// failingBox builds a box that ends with exit code 1 before the program starts, as bwrap does.
type failingBox struct{ boundary.Boundary }

func (b failingBox) Command(ctx context.Context, box boundary.Box, _ string, args ...string) (*boundary.Command, error) {
	return b.Boundary.Command(ctx, box, "/nonexistent/program", args...)
}

func TestACheckThatFailsItselfIsUnknown(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]rigOption{
		"no box can be built":              func(o *runner.Options) { o.Boundary = noBox{} },
		"the program does not start in it": func(o *runner.Options) { o.Boundary = failingBox{o.Boundary} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g, _ := codexRig(t, statusProgram(t, "auth.json", ""), change)
			if got := states(t, g); got[""] != agent.StateUnknown {
				t.Errorf("states = %v", got)
			}
			noHomes(t, g)
		})
	}
}

func TestAStartRemovesTheLoginsACrashedCheckLeft(t *testing.T) {
	t.Parallel()
	g, _ := codexRig(t, statusProgram(t, "auth.json", ""))
	left := filepath.Join(g.ws.Root(), "sign-in", "check-1", "home", ".codex", "auth.json")
	putFile(t, left, `{}`)
	states(t, g)
	if _, err := os.Stat(left); err == nil {
		t.Error("the login is still there")
	}
}

func TestCodexStatusRejectsIncompleteLogin(t *testing.T) {
	t.Parallel()
	g, home := codexRig(t, statusProgram(t, "auth.json", ""))
	putFile(t, filepath.Join(home, ".codex/auth.json"), `{"auth_mode":"chatgpt"}`)
	if got := states(t, g); got[""] != agent.StateSignedOut {
		t.Errorf("states = %v", got)
	}
}

func TestCodexChecksTheLoginBeforeLaunch(t *testing.T) {
	t.Parallel()
	const incomplete = `{"auth_mode":"chatgpt"}`
	for name, tc := range map[string]struct{ initial, state string }{
		"already dispatched":  {incomplete, agent.StateSignedOut},
		"changed after check": {`{"OPENAI_API_KEY":"first"}`, agent.StateSignedIn},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g, home := codexRig(t, statusProgram(t, "auth.json", `if [ "$1" = exec ]; then
  echo '{"outcome":"implemented","comment":"ok"}' > "$WINDKRAFT_RESULT_FILE"
  exit 0
fi`))
			path := filepath.Join(home, ".codex", "auth.json")
			putFile(t, path, tc.initial)
			if got := states(t, g); got[""] != tc.state {
				t.Fatalf("states = %v", got)
			}
			task := newStart("dispatched")
			start := func(wantStarts int) {
				t.Helper()
				s := newStart("dispatched", func(s *wire.Start) { s.AgentType = gen.Codex })
				s.TaskID = task.TaskID
				g.srv.send(s)
				fin := g.srv.waitFinished(s.RunID, 1)
				g.srv.ack(s.RunID)
				g.srv.mu.Lock()
				defer g.srv.mu.Unlock()
				if g.srv.started[s.RunID] != wantStarts || fin.SignedOut != (wantStarts == 0) {
					t.Fatalf("starts = %d, signed out = %t", g.srv.started[s.RunID], fin.SignedOut)
				}
			}
			putFile(t, path, incomplete)
			start(0)
			putFile(t, path, `{"OPENAI_API_KEY":"repaired"}`)
			start(1)
		})
	}
}
