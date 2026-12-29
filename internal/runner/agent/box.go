// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"path/filepath"
	"strings"
)

// BoxFiles is what an agent program needs of the home of the runner user inside
// a box. The home in the box is the one of the task. Every path is absolute and
// means the same place inside.
type BoxFiles struct {
	// Read is the configuration: it is read-only in the box.
	Read []string
	// Plugins are the configuration trees filtered for each run.
	Plugins []string
	// SharedPlugins are the corresponding paths in the default account.
	SharedPlugins []string
	// CodexConfig names the account configuration with local marketplace sources.
	CodexConfig string
	// Copy are files the program also writes: each run starts with a copy of the
	// one of the host.
	Copy []string
	// Login are the login files. They are copied into the box, removed at the end
	// of the run and copied back when the program renews its login.
	Login []string
	// State are directories the program writes. One below the home is in the home
	// of the task already, another one is kept there.
	State []string
}

// Boxed is implemented by an adapter that says what its program needs in a box.
type Boxed interface {
	BoxFiles(home string, env func(string) string) BoxFiles
}

func below(dir string, names ...string) []string {
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = filepath.Join(dir, filepath.FromSlash(name))
	}
	return out
}

func or(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

// BoxFiles of Claude Code.
func (c Claude) BoxFiles(home string, env func(string) string) BoxFiles {
	dir := or(c.Dir, or(env("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")))
	// The file of the program's own state lies beside the directory, or in it
	// when the directory is named to the program.
	state := filepath.Join(home, ".claude.json")
	if c.Dir != "" || env("CLAUDE_CONFIG_DIR") != "" {
		state = filepath.Join(dir, ".claude.json")
	}
	config := []string{"settings.json", "CLAUDE.md", "skills", "agents", "commands", "output-styles"}
	read := below(dir, config...)
	var shared []string
	if c.Dir != "" {
		// An account links what it shares with the default directory, and files
		// there name each other by the paths of that directory.
		shared = below(filepath.Join(home, ".claude"), "plugins")
		read = append(read, below(filepath.Join(home, ".claude"), config...)...)
	}
	return BoxFiles{
		Read:    read,
		Plugins: below(dir, "plugins"), SharedPlugins: shared,
		Copy:  []string{state},
		Login: below(dir, ".credentials.json"),
		State: []string{dir},
	}
}

// WithStatusLineFile returns the adapter with a status line that writes another
// file: a box cannot write the one of the runner.
func (c Claude) WithStatusLineFile(file string) Adapter {
	if c.StatusLineCommand == "" || c.StatusLineFile == "" {
		return c
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	c.StatusLineCommand = strings.ReplaceAll(c.StatusLineCommand, quote(c.StatusLineFile), quote(file))
	c.StatusLineFile = file
	return c
}

// BoxFiles of Codex.
func (c Codex) BoxFiles(home string, env func(string) string) BoxFiles {
	dir := or(c.Dir, or(env("CODEX_HOME"), filepath.Join(home, ".codex")))
	config := []string{"config.toml", "AGENTS.md", "rules", "skills", "prompts"}
	read := below(dir, config...)
	var shared []string
	if c.Dir != "" {
		shared = below(filepath.Join(home, ".codex"), "plugins", ".tmp/marketplaces")
		read = append(read, below(filepath.Join(home, ".codex"), config...)...)
	}
	return BoxFiles{
		Read:        read,
		CodexConfig: filepath.Join(dir, "config.toml"),
		Plugins:     below(dir, "plugins", ".tmp/marketplaces"), SharedPlugins: shared,
		Login: below(dir, "auth.json"),
		State: []string{dir},
	}
}

// BoxFiles of OpenCode.
func (OpenCode) BoxFiles(home string, env func(string) string) BoxFiles {
	config := or(env("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))
	data := or(env("XDG_DATA_HOME"), filepath.Join(home, ".local", "share"))
	return BoxFiles{
		Read:  below(config, "opencode"),
		Login: below(data, "opencode/auth.json"),
		State: below(data, "opencode"),
	}
}

// BoxFiles of Antigravity.
func (Antigravity) BoxFiles(home string, _ func(string) string) BoxFiles {
	dir := filepath.Join(home, ".gemini")
	return BoxFiles{
		Plugins: below(dir, "config"),
		Read:    below(dir, "GEMINI.md", "antigravity-cli/settings.json"),
		// The empty -session file tells agy to use the -unified login: without
		// it agy does not look at that file. It is not JSON, so it is no Login.
		Copy:  below(dir, "antigravity-cli/installation_id", "antigravity-cli/antigravity-oauth-token-unified-session"),
		Login: below(dir, "antigravity-cli/antigravity-oauth-token-unified", "antigravity-cli/antigravity-oauth-token", "oauth_creds.json"),
		State: []string{dir},
	}
}
