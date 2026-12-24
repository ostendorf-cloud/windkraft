// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// smokeLimit is how long the smoke run of one agent program may take.
const smokeLimit = 3 * time.Minute

// smokeSettings are the settings of the box, for the sign-in warnings of check and for --run.
type smokeSettings struct {
	workDir  string
	agentEnv []string
	// signedInOnly is the flag --signed-in-only.
	signedInOnly bool
	// The box of the agent, as a run of the service gets it.
	allowWithoutBoundary bool
	readPaths            []string
	secretFiles          []string
}

// signInWarnings names the agents that report to be signed out, asked as a run sees its login.
// The boxes of these checks lie in a root of their own, which is removed at the end: they hold
// copies of logins. An interrupt ends the checks and is returned as an error, so that the command
// does not go on.
func (a *app) signInWarnings(ctx context.Context, pre preflight, s smokeSettings, adapters []agent.Adapter) ([]string, error) {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	fail := func(err error) ([]string, error) {
		return []string{"the sign-in of the agents cannot be checked: " + err.Error()}, nil
	}
	root, err := os.MkdirTemp("", "windkraft-check-")
	if err != nil {
		return fail(err)
	}
	defer func() {
		if err := os.RemoveAll(root); err != nil {
			_, _ = fmt.Fprintln(a.stderr, "warning: remove the directory of the sign-in check:", err)
		}
	}()
	ws, err := workspace.New(root)
	if err != nil {
		return fail(err)
	}
	options := s.options(ws, adapters)
	// The environment of this process, not the filtered one of a run: that filter knows PATH, and
	// Windows usually names it Path.
	options.SignInEnv = func() []string { return config.ChildEnv(os.Environ()) }

	agents := found(adapters)
	for i := range agents {
		for _, ad := range adapters {
			if string(ad.Type()) == agents[i].Type {
				agents[i].SignedOut = func(ctx context.Context) bool { return runner.SignedOut(ctx, options, ad) }
			}
		}
	}
	warnings := host.SignInProblems(ctx, pre.exec, agents)
	if ctx.Err() != nil {
		return nil, errors.New("the check was interrupted")
	}
	return warnings, nil
}

// options are those of a runner that only looks at this host.
func (s smokeSettings) options(ws *workspace.Workspace, adapters []agent.Adapter) runner.Options {
	// No usage and no status line: the files of the service stay as they are.
	return runner.Options{
		Workspace: ws, Adapters: adapters, AgentEnv: s.agentEnv, Usage: false, Logger: slog.New(slog.DiscardHandler),
		Boundary: newBoundary(), AllowWithoutBoundary: s.allowWithoutBoundary, BoundaryReadPaths: s.readPaths,
		// The work directory of the service holds its tasks and their logins.
		HidePaths: append(hidden(s.secretFiles), s.workDir),
	}
}

// smokeRuns starts every agent program that was found once, one after another, and returns a
// problem for each that did not pass. With signedInOnly it leaves out a program that says it is
// signed out. It puts the last output of such a run into screens,
// under its problem.
//
// It works in a root of its own below the work directory and removes it at the end, so a
// running runner is never touched: a start removes the temporary folders of its root. The root
// is below the work directory, because the trust dialog of Claude Code is accepted there.
func (a *app) smokeRuns(ctx context.Context, s smokeSettings, adapters []agent.Adapter, screens map[string]string) []string {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	fail := func(err error) []string { return []string{"the smoke run cannot start: " + err.Error()} }
	if err := os.MkdirAll(s.workDir, 0o700); err != nil {
		return fail(err)
	}
	root, err := os.MkdirTemp(s.workDir, "smoke-")
	if err != nil {
		return fail(err)
	}
	defer func() {
		if err := os.RemoveAll(root); err != nil {
			_, _ = fmt.Fprintln(a.stderr, "warning: remove the directory of the smoke run:", err)
		}
	}()
	ws, err := workspace.New(root)
	if err != nil {
		return fail(err)
	}
	options := s.options(ws, adapters)

	var problems []string
	for _, ad := range adapters {
		if ad.Probe() != nil {
			continue
		}
		signedOut := s.signedInOnly && ctx.Err() == nil && runner.SignedOut(ctx, options, ad)
		// Also after the sign-in check: a check that an interrupt cut off does not say signed out.
		if ctx.Err() != nil {
			return append(problems, "the smoke run was interrupted before every agent program was started")
		}
		if signedOut {
			_, _ = fmt.Fprintf(a.stdout, "smoke run of %s left out: it is not signed in\n", ad.Type())
			continue
		}
		_, _ = fmt.Fprintf(a.stdout, "smoke run of %s started, it can take %d minutes\n", ad.Type(), int(smokeLimit.Minutes()))
		res := runner.Smoke(ctx, options, ad, smokeLimit)
		if res.Problem == "" {
			_, _ = fmt.Fprintf(a.stdout, "smoke run of %s passed\n", ad.Type())
			continue
		}
		problem := fmt.Sprintf("smoke run of %s failed: %s", ad.Type(), res.Problem)
		problems = append(problems, problem)
		screens[problem] = res.Screen
		if ctx.Err() != nil {
			break
		}
	}
	return problems
}
