// SPDX-License-Identifier: Elastic-2.0

// Package plugins compares the Claude Code plugins a repository enables with
// the plugins that are installed on the host of the runner.
package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
)

// Plugin is a plugin that is installed and enabled on the host.
type Plugin struct {
	// ID is name@marketplace.
	ID      string
	Version string
	// Skills are the names of the directories under skills/ of the plugin.
	Skills []string
}

// Enabled returns the plugins the repository in dir enables in the committed
// .claude/settings.json, sorted. Only entries with the value true count. A
// missing file or key gives an empty list.
func Enabled(dir string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, ".claude", "settings.json")) //nolint:gosec // a fixed path in the worktree
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read .claude/settings.json: %w", err)
	}
	var settings struct {
		EnabledPlugins map[string]any `json:"enabledPlugins"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, fmt.Errorf("parse .claude/settings.json: %w", err)
	}
	var ids []string
	for id, on := range settings.EnabledPlugins {
		if on == true { //nolint:govet,staticcheck // the value is any: only a JSON true counts
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

// listEntry is one element of `claude plugin list --json`. Verified with
// Claude Code 2.1.345 after `claude plugin install`: the fields are id
// (name@marketplace), version, scope, enabled and installPath. Built-in
// plugins have an id ending in @builtin and no installPath; the plugin
// directory holds skills/<name>/.
type listEntry struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	Enabled     bool   `json:"enabled"`
	InstallPath string `json:"installPath"`
}

// Loaded runs `<binary> plugin list --json` and returns the enabled plugins
// that are not built in.
func Loaded(ctx context.Context, run checks.Exec, binary string) ([]Plugin, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := run(ctx, binary, "plugin", "list", "--json")
	if err != nil {
		return nil, fmt.Errorf("list plugins: %w", err)
	}
	if out.ExitCode != 0 {
		return nil, fmt.Errorf("list plugins: %s exited with code %d: %s", binary, out.ExitCode, firstLine(out.Stderr))
	}
	var entries []listEntry
	if err := json.Unmarshal([]byte(out.Stdout), &entries); err != nil {
		return nil, fmt.Errorf("parse the plugin list: %w", err)
	}
	var installed map[string]string // only read when an entry has no installPath
	var loaded []Plugin
	for _, e := range entries {
		if !e.Enabled || e.ID == "" || strings.HasSuffix(e.ID, "@builtin") {
			continue
		}
		path := e.InstallPath
		if path == "" {
			if installed == nil {
				installed = installPaths()
			}
			path = installed[e.ID]
		}
		loaded = append(loaded, Plugin{ID: e.ID, Version: e.Version, Skills: skills(path)})
	}
	return loaded, nil
}

// installPaths reads ~/.claude/plugins/installed_plugins.json (version 2:
// plugins maps an id to a list of installs, each with an installPath).
func installPaths() map[string]string {
	paths := map[string]string{}
	home, err := os.UserHomeDir()
	if err != nil {
		return paths
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json")) //nolint:gosec // a fixed path in the home directory
	if err != nil {
		return paths
	}
	var file struct {
		Plugins map[string][]struct {
			InstallPath string `json:"installPath"`
		} `json:"plugins"`
	}
	if json.Unmarshal(data, &file) != nil {
		return paths
	}
	for id, installs := range file.Plugins {
		if len(installs) > 0 {
			paths[id] = installs[0].InstallPath
		}
	}
	return paths
}

// skills returns the sorted names of the directories under dir/skills.
func skills(dir string) []string {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(dir, "skills"))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names
}

// Missing returns the enabled plugins that are not loaded.
func Missing(enabled []string, loaded []Plugin) []string {
	var missing []string
	for _, id := range enabled {
		if !slices.ContainsFunc(loaded, func(p Plugin) bool { return p.ID == id }) {
			missing = append(missing, id)
		}
	}
	return missing
}

// Line is the line of the brief: the names of the loaded plugins. It is empty
// when there are none. Pass only the plugins the repository enables.
func Line(loaded []Plugin) string {
	if len(loaded) == 0 {
		return ""
	}
	// One name per plugin: the command line tool lists a plugin once for every
	// worktree it was installed in, which made this line hundreds of names long.
	names := make([]string, 0, len(loaded))
	for _, p := range loaded {
		if !slices.Contains(names, p.ID) {
			names = append(names, p.ID)
		}
	}
	return "Plugins loaded in this session: " + strings.Join(names, ", ") + ". Their skills hold the conventions of the repository."
}

// Enabling returns the loaded plugins that the repository enables.
func Enabling(enabled []string, loaded []Plugin) []Plugin {
	var out []Plugin
	for _, p := range loaded {
		if slices.Contains(enabled, p.ID) {
			out = append(out, p)
		}
	}
	return out
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
