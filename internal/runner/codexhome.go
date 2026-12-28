// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// privateCodexHome keeps direct commands on the same copy-back path as
// boxed commands. Existing configuration and session directories stay shared.
func (r *Runner) privateCodexHome(env []string) ([]string, func(), error) {
	local, finish, err := r.prepareCodexHome(env, false)
	if err != nil {
		return nil, nil, err
	}
	return local, func() { _ = finish(true) }, nil
}

type finishHome func(success bool) error

func (r *Runner) prepareCodexHome(env []string, create bool) ([]string, finishHome, error) {
	home, finish, err := r.openCodexHome(agent.CodexHome(env), create)
	if err != nil {
		return nil, nil, err
	}
	return withCodexHome(env, home), finish, nil
}

func withCodexHome(env []string, home string) []string {
	env = without(env, []string{"CODEX_HOME"})
	if home == "" {
		return env
	}
	return append(env, "CODEX_HOME="+home)
}

func (r *Runner) openCodexHome(dir string, create bool) (string, finishHome, error) {
	parent := filepath.Join(r.o.Workspace.Root(), signInHomes)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", nil, err
	}
	return r.logins.privateHome(parent, dir, create, r.log)
}

// SignInCodex runs the standalone runner sign-in command with a private login.
// The command may run alongside the service, so only auth.lock is shared.
func SignInCodex(cmd *exec.Cmd) error {
	var l logins
	local, done, err := l.privateHome("", agent.CodexHome(cmd.Env), true, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	cmd.Env = withCodexHome(cmd.Env, local)
	err = cmd.Run()
	if installErr := done(err == nil); installErr != nil {
		return installErr
	}
	return err
}

func (l *logins) privateHome(parent, dir string, create bool, log *slog.Logger) (string, finishHome, error) {
	if !filepath.IsAbs(dir) {
		return "", nil, errors.New("the Codex login directory must be absolute")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	if agent.CodexKeyring(dir) {
		return dir, func(bool) error { return nil }, nil
	}
	// The first run must create its transcript in the same place resume reads.
	if err := os.MkdirAll(filepath.Join(dir, "sessions"), 0o700); err != nil {
		return "", nil, err
	}
	home, err := os.MkdirTemp(parent, "codex-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(home) }
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		cleanup()
		return "", nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "auth.json" || name == "auth.lock" {
			continue
		}
		if err := os.Symlink(filepath.Join(dir, name), filepath.Join(home, name)); err != nil {
			cleanup()
			return "", nil, err
		}
	}
	b, err := l.add(home, []loginFile{{host: filepath.Join(dir, "auth.json"), name: "auth.json", codex: true, create: create}}, log)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return home, func(success bool) error {
		defer cleanup()
		if !create {
			l.remove(b)
			return nil
		}
		b.group.mu.Lock()
		defer b.group.mu.Unlock()
		defer delete(b.group.live, b)
		if !success {
			return nil
		}
		data, err := hostLogin(filepath.Join(home, "auth.json"))
		if err != nil || agent.CodexCredential(data) == "" {
			return errors.New("the Codex credentials are incomplete")
		}
		l.syncLocked(b)
		installed, err := hostLogin(b.files[0].host)
		if err != nil || !bytes.Equal(installed, data) {
			return errors.New("the Codex login could not be installed")
		}
		return nil
	}, nil
}
