// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/accounts"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
)

// signInCommand signs a further account of an agent program in on this host. It
// needs no server and no token.
func (a *app) signInCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "sign-in <claude|codex> <account>",
		Short: "Sign a further account of an agent program in on this host",
		Long: "Sign a further account of Claude Code or Codex in on this host. Run it as the user of the runner. " +
			"The login goes into a directory of its own, ~/" + accounts.Dir + "/<program>/<account>, and the default login stays. " +
			"The account is the name it has on the Providers page.",
		Args: cobra.ExactArgs(2),
		RunE: a.signIn,
	}
}

func (a *app) signIn(cmd *cobra.Command, args []string) error {
	agentType, account := gen.AgentType(args[0]), args[1]
	if !accounts.Supported(agentType) {
		return a.fail(fmt.Errorf("sign-in works for claude and codex, not %q", args[0]))
	}
	file, err := a.file(cmd)
	if err != nil {
		return a.fail(err)
	}
	binaries := config.ResolveBinaries(a.flags, file, a.lookup)
	binary := map[gen.AgentType]string{gen.Claude: binaries.Claude, gen.Codex: binaries.Codex}[agentType]
	if binary == "" {
		return a.fail(fmt.Errorf("the runner settings switch %s off", agentType))
	}
	workDir, err := config.ResolveWorkDir(a.flags, file, a.lookup)
	if err != nil {
		return a.fail(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return a.fail(err)
	}
	dir, warnings, err := accounts.Prepare(home, agentType, account, workDir)
	if err != nil {
		return a.fail(err)
	}
	for _, w := range warnings {
		_, _ = fmt.Fprintln(a.stderr, "warning:", w)
	}
	var login agent.Adapter = agent.Claude{Binary: binary, Dir: dir}
	command := agent.Command{Path: binary, Args: []string{"auth", "login"}}
	if agentType == gen.Codex {
		codex := agent.Codex{Binary: binary, Dir: dir}
		login, command = codex, codex.SignInCommand()
	}
	// The program answers an interrupt of the terminal itself: this command waits for it.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	run := exec.CommandContext(context.WithoutCancel(cmd.Context()), command.Path, command.Args...) //nolint:gosec // The program is the one of the settings.
	run.Env = config.ChildEnv(os.Environ())                                                         // The token of the runner stays here.
	if l, ok := login.(agent.LoginEnv); ok {
		run.Env = l.LoginEnv(run.Env)
	}
	run.Stdin, run.Stdout, run.Stderr = cmd.InOrStdin(), a.stdout, a.stderr
	var exit *exec.ExitError
	if agentType == gen.Codex {
		err = runner.SignInCodex(run)
	} else {
		err = run.Run()
	}
	switch {
	case errors.As(err, &exit):
		return exitError{code: max(exit.ExitCode(), 1)}
	case err != nil:
		return a.fail(err)
	}
	return nil
}
