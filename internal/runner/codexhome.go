// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"os"
	"path/filepath"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// privateCodexHome keeps direct commands on the same copy-back path as
// boxed commands. Existing configuration and session directories stay shared.
func (r *Runner) privateCodexHome(env []string, create bool) ([]string, func(), error) {
	dir := agent.CodexHome(env)
	if !filepath.IsAbs(dir) {
		return env, func() {}, nil
	}
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, nil, err
		}
	}
	parent := filepath.Join(r.o.Workspace.Root(), signInHomes)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return nil, nil, err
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
	b, err := r.logins.add(home, []loginFile{{host: filepath.Join(dir, "auth.json"), name: "auth.json", codex: true, create: create}}, r.log)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return append(without(env, []string{"CODEX_HOME"}), "CODEX_HOME="+home), func() { r.logins.remove(b); cleanup() }, nil
}
