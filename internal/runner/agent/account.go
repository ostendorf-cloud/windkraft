// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"slices"
	"strings"
)

// MultiAccount is implemented by an adapter whose program can use a login
// directory of its own beside its default login.
type MultiAccount interface {
	// ForLogin returns the adapter of the account whose login is in dir.
	ForLogin(dir string) Adapter
}

// LoginEnv is implemented by an adapter of a program with several accounts. It
// makes an environment use the login of the adapter. The default login keeps
// the environment as it is.
type LoginEnv interface {
	LoginEnv(env []string) []string
}

// loginEnv points an environment at a login directory. It removes the variables
// that would make the program use another login than the one of the directory,
// such as a key or a service token of the runner.
func loginEnv(env []string, dirVar, dir string, override []string) []string {
	if dir == "" {
		return env
	}
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == dirVar || slices.Contains(override, name)
	})
	return append(out, dirVar+"="+dir)
}

// ForLogin returns Claude Code with the login in dir. The status line of the
// account has a file of its own, so the limits of two accounts stay apart.
func (c Claude) ForLogin(dir string) Adapter {
	c.Dir = dir
	if c.StatusLineFor != nil {
		c.StatusLineCommand, c.StatusLineFile = c.StatusLineFor(dir)
	} else {
		c.StatusLineCommand, c.StatusLineFile = "", ""
	}
	return c
}

// LoginEnv sets CLAUDE_CONFIG_DIR for an account with a login of its own.
func (c Claude) LoginEnv(env []string) []string {
	return loginEnv(env, "CLAUDE_CONFIG_DIR", c.Dir,
		[]string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX"})
}

// ForLogin returns Codex with the login in dir.
func (c Codex) ForLogin(dir string) Adapter {
	c.Dir = dir
	return c
}

// LoginEnv sets CODEX_HOME for an account with a login of its own.
func (c Codex) LoginEnv(env []string) []string {
	return loginEnv(env, "CODEX_HOME", c.Dir, codexKeys)
}
