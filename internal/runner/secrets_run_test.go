// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Every fixture is built from two parts, so this file never holds what the
// push check refuses.
var fakeGitHubToken = "ghp_" + strings.Repeat("a1B2c3", 6)

func caughtFrames(s *server) []wire.SecretCaught {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.caught)
}

func TestARunKeepsSecretsOutOfOutputResultAndError(t *testing.T) {
	t.Setenv("MISE_GITHUB_TOKEN", "value-of-the-mise-token-of-the-test")
	t.Setenv("SOMETHING_ELSE", "1")
	for name, rigFor := range map[string]func(*testing.T) *rig{
		"terminal": func(t *testing.T) *rig { return newRig(t) },
		"headless": headlessRig,
	} {
		t.Run(name, func(t *testing.T) {
			g := rigFor(t)
			start := newStart("mode=leak\nleak="+ghLogin[:10]+" "+ghLogin[10:]+"\n", func(s *wire.Start) { s.ReadToken = "wkt_" + "read-token-of-this-run" })
			g.start()
			g.srv.send(start)
			fin := g.srv.waitFinished(start.RunID, 1)
			out := g.srv.output(start.RunID)

			spool := out + deref(fin.Result) + deref(fin.Error)
			for _, secret := range []string{ghLogin, "read-token-of-this-run"} {
				if strings.Contains(spool, secret) {
					t.Errorf("%q left the runner:\n%s", secret, spool)
				}
			}
			if !strings.Contains(out, "token [secret removed: GitHub login] read [secret removed: run token]") {
				t.Errorf("output:\n%s", out)
			}
			if fin.Result == nil || !strings.Contains(*fin.Result, "the token is [secret removed: GitHub login]") || fin.Error != nil {
				t.Errorf("finished: %q %q", deref(fin.Result), deref(fin.Error))
			}
			for _, gone := range []string{"env MISE_GITHUB_TOKEN", "env SOMETHING_ELSE"} {
				if strings.Contains(out, gone+"\r") {
					t.Errorf("%q reached the agent", gone)
				}
			}
			if !strings.Contains(out, "env PATH\r") {
				t.Errorf("no environment in the output:\n%s", out)
			}
			// Once per login, though the GitHub login showed twice.
			got := caughtFrames(g.srv)
			want := []wire.SecretCaught{
				{Type: wire.TypeSecretCaught, RunID: start.RunID, Place: wire.PlaceOutput, Source: "github_login"},
				{Type: wire.TypeSecretCaught, RunID: start.RunID, Place: wire.PlaceOutput, Source: "run_token"},
			}
			if !slices.Equal(got, want) {
				t.Errorf("caught = %+v", got)
			}
		})
	}
}

func TestARunThatCommitsASecretIsNotPushed(t *testing.T) {
	for name, c := range map[string]struct {
		leak string
		want []wire.SecretCaught
	}{
		// A commit that only matches a pattern is repaired by the agent: no message.
		"pattern":     {leak: fakeGitHubToken[:8] + " " + fakeGitHubToken[8:]},
		"known value": {leak: ghLogin[:10] + " " + ghLogin[10:], want: []wire.SecretCaught{{Place: wire.PlaceCommit, Source: "github_login"}}},
	} {
		t.Run(name, func(t *testing.T) {
			g := newRig(t)
			start := newStart("mode=leak_commit\nleak=" + c.leak + "\n")
			g.start()
			g.srv.send(start)
			fin := g.srv.waitFinished(start.RunID, 1)
			if fin.Result != nil || fin.Pushed == nil || *fin.Pushed {
				t.Errorf("finished: %+v", fin)
			}
			if msg := deref(fin.Error); !strings.Contains(msg, "file config.txt") || !strings.Contains(msg, "Rewrite the commit") || strings.Contains(msg, ghLogin) || strings.Contains(msg, fakeGitHubToken) {
				t.Errorf("error = %q", msg)
			}
			got := caughtFrames(g.srv)
			for i := range got {
				got[i].Type, got[i].RunID = "", [16]byte{}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("caught = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestTheProblemsOfTheHelloAndARefusalHoldNoSecret(t *testing.T) {
	g := newRig(t, func(o *runner.Options) {
		o.HostProblems = hostProblem(ghLogin)
		o.RepositoryPreflight = repositoryProblem(ghLogin)
	})
	start := newStart("mode=ok\n")
	g.start()
	g.srv.send(start)
	g.srv.waitFor("a refusal", func() bool { return len(g.srv.refused[start.RunID]) == 1 })
	hello := g.srv.current().hello
	all := strings.Join(hello.Problems, " ") + g.srv.refused[start.RunID][0].Reason
	if strings.Contains(all, ghLogin) || strings.Count(all, "[secret removed: GitHub login]") != 2 {
		t.Errorf("problems and reason: %q", all)
	}
	if got := caughtFrames(g.srv); len(got) != 1 || got[0].Place != wire.PlaceError {
		t.Errorf("caught = %+v", got)
	}
}

func TestASecretVariableOfTheRunnerIsReportedByName(t *testing.T) {
	t.Setenv("DB_PASSWORD", "value-of-the-database-password")
	// The variable reaches the agent only when the settings name it.
	g := newRig(t, func(o *runner.Options) { o.AgentEnv = append(o.AgentEnv, "DB_PASSWORD") })
	start := newStart("mode=leak\nleak=value-of-the- database-password\n")
	g.start()
	g.srv.send(start)
	g.srv.waitFinished(start.RunID, 1)
	if out := g.srv.output(start.RunID); !strings.Contains(out, "env DB_PASSWORD\r") || strings.Contains(out, os.Getenv("DB_PASSWORD")) {
		t.Errorf("output:\n%s", out)
	}
	if got := caughtFrames(g.srv); len(got) != 1 || got[0].Source != "variable" || got[0].Name != "DB_PASSWORD" {
		t.Errorf("caught = %+v", got)
	}
}

func hostProblem(secret string) func(context.Context) []string {
	return func(context.Context) []string { return []string{"the host shows " + secret} }
}

func repositoryProblem(secret string) func(context.Context, string, uuid.UUID) host.RepositoryResult {
	return func(context.Context, string, uuid.UUID) host.RepositoryResult {
		return host.RepositoryResult{Problems: []string{"the repository shows " + secret}}
	}
}

// deref is the text of an optional field of a frame.
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
