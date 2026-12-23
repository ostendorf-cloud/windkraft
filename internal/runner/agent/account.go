// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"path/filepath"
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

// claudeLoginVars are the variables that give Claude Code another login than the one of its
// directory: keys, tokens and where to read them, identity federation, and the switches to another
// provider. Checked against Claude Code 2.1.354 with `claude auth status`.
var claudeLoginVars = []string{
	"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_AWS_API_KEY", "ANTHROPIC_CONFIG_DIR", "ANTHROPIC_CUSTOM_HEADERS",
	"ANTHROPIC_FOUNDRY_API_KEY", "ANTHROPIC_FOUNDRY_AUTH_TOKEN",
	"ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_IDENTITY_TOKEN", "ANTHROPIC_IDENTITY_TOKEN_FILE",
	"ANTHROPIC_ORGANIZATION_ID", "ANTHROPIC_PROFILE", "ANTHROPIC_UNIX_SOCKET", "ANTHROPIC_WORKSPACE_ID",
	"CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR", "CLAUDE_CODE_GATEWAY_TOKEN_FILE_DESCRIPTOR",
	"CLAUDE_CODE_HFI_BEARER_TOKEN", "CLAUDE_CODE_HOST_CREDS_FILE",
	"CLAUDE_CODE_OAUTH_REFRESH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR",
	"CLAUDE_SECURESTORAGE_CONFIG_DIR",
	"CLAUDE_CODE_SESSIONS_OAUTH_TOKEN", "CLAUDE_CODE_SESSION_ACCESS_TOKEN",
	"CLAUDE_CODE_WEBSOCKET_AUTH_FILE_DESCRIPTOR",
	"CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_CODE_USE_BEDROCK",
	"CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_GATEWAY_AUTH", "CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_VERTEX",
}

// codexLoginVars are the same for Codex: the keys, an access token and workload identity.
// OPENAI_API_KEY is one of them although `codex exec` does not use it for its default login.
var codexLoginVars = []string{
	codexKey, "OPENAI_API_KEY", "CODEX_ACCESS_TOKEN", "OPENAI_FEDERATION_RULE_ID",
	"OPENAI_IDENTITY_TOKEN_FILE", "OPENAI_IDENTITY_TOKEN_SOURCE", "OPENAI_SPIFFE_AUDIENCE",
	"OPENAI_WORKLOAD_IDENTITY_CONTEXT",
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

// LoginEnv sets CLAUDE_CONFIG_DIR for an account with a login of its own. Claude Code also takes a
// login from the profiles of the Claude Console, in ~/.config/anthropic, which CLAUDE_CONFIG_DIR does
// not move: ANTHROPIC_CONFIG_DIR keeps them inside the login directory too.
func (c Claude) LoginEnv(env []string) []string {
	if c.Dir == "" {
		return env
	}
	return append(loginEnv(env, "CLAUDE_CONFIG_DIR", c.Dir, claudeLoginVars), "ANTHROPIC_CONFIG_DIR="+filepath.Join(c.Dir, "anthropic"))
}

// ForLogin returns Codex with the login in dir.
func (c Codex) ForLogin(dir string) Adapter {
	c.Dir = dir
	return c
}

// LoginEnv sets CODEX_HOME for an account with a login of its own.
func (c Codex) LoginEnv(env []string) []string {
	return loginEnv(env, "CODEX_HOME", c.Dir, codexLoginVars)
}
