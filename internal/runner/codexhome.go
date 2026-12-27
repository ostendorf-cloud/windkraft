// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// privateCodexHome keeps direct commands on the same copy-back path as
// boxed commands. Existing configuration and session directories stay shared.
func (r *Runner) privateCodexHome(env []string, create bool) ([]string, func(), error) {
	parent := filepath.Join(r.o.Workspace.Root(), signInHomes)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return nil, nil, err
	}
	return r.logins.privateHome(parent, env, create, r.log)
}

// SignInCodex runs the standalone runner sign-in command with a private login.
// The command may run alongside the service, so only auth.lock is shared.
func SignInCodex(cmd *exec.Cmd) error {
	var l logins
	local, done, err := l.privateHome("", cmd.Env, true, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	defer done()
	cmd.Env = local
	if err := cmd.Run(); err != nil {
		_ = os.Remove(filepath.Join(agent.CodexHome(local), "auth.json"))
		return err
	}
	data, err := hostLogin(filepath.Join(agent.CodexHome(local), "auth.json"))
	if os.IsNotExist(err) {
		return nil
	} // A login in the system keyring has no file.
	if err != nil || agent.CodexCredential(data) == "" {
		return errors.New("the Codex credentials are incomplete")
	}
	return nil
}

func (l *logins) privateHome(parent string, env []string, create bool, log *slog.Logger) ([]string, func(), error) {
	dir := agent.CodexHome(env)
	if !filepath.IsAbs(dir) {
		return nil, nil, errors.New("the Codex login directory must be absolute")
	}
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, nil, err
		}
	}
	home, err := os.MkdirTemp(parent, "codex-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(home) }
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		cleanup()
		return nil, nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "auth.json" || name == "auth.lock" {
			continue
		}
		if err := os.Symlink(filepath.Join(dir, name), filepath.Join(home, name)); err != nil {
			cleanup()
			return nil, nil, err
		}
	}
	b, err := l.add(home, []loginFile{{host: filepath.Join(dir, "auth.json"), name: "auth.json", codex: true, create: create}}, log)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return append(without(env, []string{"CODEX_HOME"}), "CODEX_HOME="+home), func() { l.remove(b); cleanup() }, nil
}
