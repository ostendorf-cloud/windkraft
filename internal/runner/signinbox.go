// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
)

// signInHomes is the directory below the work directory with the homes of running sign-in checks.
// A start of the runner removes what a crash left there: they hold copies of logins.
const signInHomes = "sign-in"

// signInBoxLimit bounds a check with its box. The server waits 75 seconds for the answer.
const signInBoxLimit = time.Minute

// signInStatus asks a program for its sign-in state. With a box the program sees the files a run
// gets. A check that fails itself is unknown, which keeps no run away.
func (r *Runner) signInStatus(ctx context.Context, a agent.Adapter, reporter agent.SignInReporter) agent.SignInStatus {
	env := r.signInEnv(a)
	unknown := func(err error) agent.SignInStatus {
		r.log.Warn("cannot read a sign-in state in the box", "agent_type", a.Type(), "error", err)
		return agent.SignInStatus{State: agent.StateUnknown, Reason: agent.ReasonStatusFailed}
	}
	program := a.Program()
	if _, ok := a.(agent.Boxed); !ok || program == "" {
		return reporter.SignInStatus(ctx, env, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, signInBoxLimit)
	defer cancel()
	if err := r.sandbox.Probe(ctx); err != nil {
		return unknown(err)
	}
	if !r.sandbox.Boxed() {
		if a.Type() == "codex" {
			local, done, err := r.privateCodexHome(env, false)
			if err != nil {
				return unknown(err)
			}
			defer done()
			return reporter.SignInStatus(ctx, local, nil)
		}
		return reporter.SignInStatus(ctx, env, nil)
	}
	run, done, err := r.signInBox(ctx, a, program, &env)
	if err != nil {
		return unknown(err)
	}
	defer done()
	st := reporter.SignInStatus(ctx, env, run)
	if st.State == agent.StateSignedIn {
		return st
	}
	// A box that cannot start the program ends with exit code 1 too, as a program that is signed out.
	if out, err := run(ctx, program, "--version"); err != nil || out.ExitCode != 0 {
		return unknown(errors.Join(errors.New("the agent program does not run in the box"), err))
	}
	return st
}

// signInBox builds the box of a sign-in check, with a home of its own. done stores a renewed login
// back and removes the home.
func (r *Runner) signInBox(ctx context.Context, a agent.Adapter, program string, statusEnv *[]string) (run checks.Exec, done func(), err error) {
	base := r.o.Workspace.BaseEnv()
	getenv := lookupEnv(base)
	realHome := getenv("HOME")
	if !filepath.IsAbs(realHome) {
		return nil, nil, errors.New("the box needs HOME of the runner user")
	}
	parent := filepath.Join(r.o.Workspace.Root(), signInHomes)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return nil, nil, err
	}
	dir, err := os.MkdirTemp(parent, "check-")
	if err != nil {
		return nil, nil, err
	}
	var b *runBox
	remove := func() {
		if b != nil {
			r.logins.remove(b.logins)
		}
		if err := os.RemoveAll(dir); err != nil {
			r.log.Warn("remove the home of a sign-in check", "error", err)
		}
	}
	// A box that is not returned leaves neither a login nor its home.
	ready := false
	defer func() {
		if !ready {
			remove()
		}
	}()
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		return nil, nil, err
	}
	if b, err = r.homeBox(a, getenv, realHome, home, nil, r.log); err != nil {
		return nil, nil, err
	}
	b.addPrograms(ctx, base, program)
	if r.o.BoxExtra != nil {
		r.o.BoxExtra(&b.box)
	}
	if err := b.mountPoints(); err != nil {
		return nil, nil, fmt.Errorf("prepare the home of the check: %w", err)
	}
	env := *statusEnv
	if a.Type() == "codex" && len(b.logins.files) == 1 {
		*statusEnv = append(without(env, []string{"CODEX_HOME"}), "CODEX_HOME="+filepath.Dir(filepath.Join(home, b.logins.files[0].name)))
	}
	env = append(without(env, []string{"TMPDIR", "TMP", "TEMP"}), "TMPDIR=/tmp")
	ready = true
	return func(ctx context.Context, name string, args ...string) (checks.Output, error) {
		cmd, err := b.command(ctx, realHome, env, name, args...)
		if err != nil {
			return checks.Output{}, err
		}
		return checks.Run(ctx, cmd.Cmd, name, agent.SignInTimeout, cmd.Started, cmd.Close)
	}, remove, nil
}
