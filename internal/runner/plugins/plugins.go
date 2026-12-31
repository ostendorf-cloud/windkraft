// SPDX-License-Identifier: Elastic-2.0

// Package plugins compares the plugins a repository enables with
// the plugins that are installed on the host of the runner.
package plugins

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
)

// Plugin is a plugin that is installed on the host.
type Plugin struct {
	// ID is name@marketplace, or the bare name reported by Antigravity.
	ID       string
	Disabled bool
	Version  string
	// Skills are the names of the directories under skills/ of the plugin.
	Skills []string
}

// Label is id@version, or only the id when the version is not known.
func (p Plugin) Label() string {
	if p.Version == "" {
		return p.ID
	}
	return p.ID + "@" + p.Version
}

// maxSettings is the most bytes of the settings of a repository that are read.
const maxSettings = 1 << 20

// readInside reads a regular file below dir. An agent writes the directory, so a
// link never leads out of it and a pipe never blocks.
func readInside(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	st, err := root.Stat(name)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxSettings {
		return nil, errors.New("not a regular file of at most 1 MiB")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, maxSettings))
}

// Enabled returns the plugins the repository in dir enables in the committed
// .claude/settings.json, sorted. Only entries with the value true count. A
// missing file or key gives an empty list.
func Enabled(dir string) ([]string, error) {
	data, err := readInside(dir, filepath.Join(".claude", "settings.json"))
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
//
// The command lists every install on the host, also those of other folders: an
// install of the scope project or local names its folder in projectPath. A
// session loads the first entry of a plugin in list order that has no
// projectPath or has the folder of the session as projectPath. The scope does
// not decide. Verified with Claude Code 2.1.354, which does not document it.
//
// A plugin the session cannot load, for example without the manifest of its
// marketplace, stays enabled and names the reason in errors. Broken hooks or
// MCP servers of a loaded plugin are not in errors (2.1.354).
type listEntry struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	Enabled     bool   `json:"enabled"`
	InstallPath string `json:"installPath"`
	ProjectPath string `json:"projectPath"`

	Errors []json.RawMessage `json:"errors"`
}

// Loaded runs `<binary> plugin list --json` and returns the enabled plugins
// that are not built in, as a session in the folder dir loads them: one per id.
// With an empty dir only installs for the whole host count.
func Loaded(ctx context.Context, run checks.Exec, binary, dir string) ([]Plugin, error) {
	return Inventory(ctx, run, "claude", binary, dir)
}

// CodexManifests reads only the catalogs of local marketplaces. Codex
// validates them even for plugins already installed in its cache. Leave
// missing or unreadable sources to the native inventory diagnostic.
func CodexManifests(config string) map[string][]byte {
	var cfg struct {
		Marketplaces map[string]struct {
			Type   string `toml:"source_type"`
			Source string `toml:"source"`
		} `toml:"marketplaces"`
	}
	data, err := os.ReadFile(config) //nolint:gosec // the account configuration mounted in the box
	if err != nil || toml.Unmarshal(data, &cfg) != nil {
		return nil
	}
	files := map[string][]byte{}
	for _, market := range cfg.Marketplaces {
		if market.Type != "local" || !filepath.IsAbs(market.Source) {
			continue
		}
		for _, name := range []string{".agents/plugins/marketplace.json", ".claude-plugin/marketplace.json"} {
			if data, err := readInside(market.Source, name); err == nil {
				files[filepath.Join(market.Source, name)] = data
			}
		}
	}
	return files
}

// CodexConfig applies the same per-command overrides to inventory and sessions.
// Codex treats quotes around a plugin ID in a dotted override as literal characters.
func CodexConfig() []string {
	return []string{
		"-c", "features.omit_skill_descriptions=false",
		"-c", "plugins.pages@openai-curated-remote.enabled=false",
		"-c", "plugins.work-pets@openai-curated-remote.enabled=false",
		"-c", "plugins.plugin-management@openai-curated-remote.enabled=false",
	}
}

// Inventory lists active plugins using the program's native format.
func Inventory(ctx context.Context, run checks.Exec, program, binary, dir string) ([]Plugin, error) {
	return InventoryIn(ctx, run, program, binary, dir, ClaudeTree{})
}

// ClaudeTree maps the plugin directories visible to Claude to their filtered
// copy. The zero value reads installations on the host.
type ClaudeTree struct {
	RecordDir string
	Roots     []string
	Copy      string
}

// InventoryIn checks installations against the files of this session.
func InventoryIn(ctx context.Context, run checks.Exec, program, binary, dir string, tree ClaudeTree) ([]Plugin, error) {
	installed, err := InstalledIn(ctx, run, program, binary, dir, tree)
	return slices.DeleteFunc(installed, func(p Plugin) bool { return p.Disabled }), err
}

// InstalledIn includes disabled installations where the program reports them.
// Only active installations provide skills to the session.
func InstalledIn(ctx context.Context, run checks.Exec, program, binary, dir string, tree ClaudeTree) ([]Plugin, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := []string{"plugin", "list", "--json"}
	if program == "codex" {
		args = append(args, CodexConfig()...)
		args = append(args, "--disable", "remote_plugin")
	}
	out, err := run(ctx, binary, args...)
	if err != nil {
		return nil, fmt.Errorf("list plugins: %w", err)
	}
	if out.ExitCode != 0 {
		return nil, fmt.Errorf("list plugins: %s exited with code %d: %s", binary, out.ExitCode, firstLine(out.Stderr))
	}
	if program == "claude" {
		return tree.claudePlugins(out.Stdout, dir)
	}
	return ParseInstalled(program, out.Stdout)
}

// Parse decodes a successful plugin list. Only Claude has project installs.
func Parse(program, data, dir string) ([]Plugin, error) {
	if program == "claude" {
		installed, err := ClaudeTree{}.claudePlugins(data, dir)
		return slices.DeleteFunc(installed, func(p Plugin) bool { return p.Disabled }), err
	}
	installed, err := ParseInstalled(program, data)
	return slices.DeleteFunc(installed, func(p Plugin) bool { return p.Disabled }), err
}

// ParseInstalled includes disabled native installations for host setup.
func ParseInstalled(program, data string) ([]Plugin, error) {
	switch program {
	case "codex":
		var list struct {
			Installed []struct {
				ID        string   `json:"pluginId"`
				Skills    []string `json:"skills"`
				Enabled   *bool
				Installed *bool
				Version   string
			}
		}
		if err := json.Unmarshal([]byte(data), &list); err != nil || list.Installed == nil {
			return nil, errors.New("invalid Codex plugin inventory")
		}
		var loaded []Plugin
		for _, entry := range list.Installed {
			if !strings.Contains(entry.ID, "@") || entry.Enabled == nil || entry.Installed == nil {
				return nil, errors.New("incomplete Codex plugin entry")
			}
			if *entry.Installed && !strings.HasSuffix(entry.ID, "@builtin") {
				loaded = append(loaded, Plugin{ID: entry.ID, Skills: entry.Skills, Disabled: !*entry.Enabled, Version: entry.Version})
			}
		}
		return loaded, nil
	case "antigravity":
		var entries []struct {
			Name    string
			Enabled *bool
			Version string
			Skills  []string
			Source  string
		}
		if err := json.Unmarshal([]byte(data), &entries); err != nil || entries == nil {
			return nil, errors.New("invalid Antigravity plugin inventory")
		}
		var loaded []Plugin
		for _, entry := range entries {
			if entry.Name == "" || entry.Enabled == nil {
				return nil, errors.New("incomplete Antigravity plugin entry")
			}
			if entry.Source != "builtin" {
				loaded = append(loaded, Plugin{ID: entry.Name, Disabled: !*entry.Enabled, Version: entry.Version, Skills: entry.Skills})
			}
		}
		return loaded, nil
	default:
		return nil, fmt.Errorf("unknown plugin program %q", program)
	}
}

func (tree ClaudeTree) claudePlugins(data, dir string) ([]Plugin, error) {
	var entries []listEntry
	if err := json.Unmarshal([]byte(data), &entries); err != nil {
		return nil, fmt.Errorf("parse the plugin list: %w", err)
	}
	if entries == nil {
		return nil, errors.New("missing Claude plugin list")
	}
	slices.SortStableFunc(entries, func(a, b listEntry) int {
		if a.Enabled == b.Enabled {
			return 0
		}
		if a.Enabled {
			return -1
		}
		return 1
	})
	session := resolve(dir)
	var installed map[string]string // only read when an entry has no installPath
	seen := map[string]bool{}
	var loaded []Plugin
	for _, e := range entries {
		if e.ID == "" || strings.HasSuffix(e.ID, "@builtin") {
			continue
		}
		if seen[e.ID] || !applies(e.ProjectPath, session) {
			continue
		}
		seen[e.ID] = true
		if len(e.Errors) > 0 {
			continue
		}
		path := e.InstallPath
		if path == "" {
			if installed == nil {
				installed = installPaths(session, cmp.Or(tree.Copy, tree.RecordDir))
			}
			path = installed[e.ID]
		}
		if tree.Copy != "" {
			path = tree.payload(path)
			if path == "" {
				continue
			}
		}
		if (path != "" || tree.RecordDir != "") && !validClaudePayload(path) {
			continue
		}
		loaded = append(loaded, Plugin{ID: e.ID, Disabled: !e.Enabled, Version: e.Version, Skills: skills(path)})
	}
	return loaded, nil
}

func (tree ClaudeTree) payload(path string) string {
	for _, root := range tree.Roots {
		if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
			return filepath.Join(tree.Copy, rel)
		}
	}
	return ""
}

// A missing cache or malformed manifest can leave an enabled entry with no
// errors. Claude also supports plugins defined entirely by the marketplace.
func validClaudePayload(path string) bool {
	root, err := os.OpenRoot(path)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	name := filepath.Join(".claude-plugin", "plugin.json")
	if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
		return true
	}
	data, err := root.ReadFile(name)
	var manifest struct {
		Name string `json:"name"`
	}
	return err == nil && json.Unmarshal(data, &manifest) == nil && strings.TrimSpace(manifest.Name) != ""
}

// applies reports whether a session in the folder session, as resolve returns
// it, loads an install with this projectPath.
func applies(projectPath, session string) bool {
	return projectPath == "" || session != "" && resolve(projectPath) == session
}

// resolve returns the absolute path of dir with its symlinks resolved, or only
// cleaned when it does not exist. An empty dir stays empty.
func resolve(dir string) string {
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if target, err := filepath.EvalSymlinks(dir); err == nil {
		return target
	}
	return filepath.Clean(dir)
}

// installPaths reads ~/.claude/plugins/installed_plugins.json (version 2:
// plugins maps an id to a list of installs, each with an installPath and, for
// one folder only, a projectPath). It returns the path a session in the folder
// session loads.
func installPaths(session, dir string) map[string]string {
	paths := map[string]string{}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return paths
		}
		dir = filepath.Join(home, ".claude", "plugins")
	}
	data, err := os.ReadFile(filepath.Join(dir, "installed_plugins.json")) //nolint:gosec // a fixed path in the home directory
	if err != nil {
		return paths
	}
	var file struct {
		Plugins map[string][]struct {
			InstallPath string `json:"installPath"`
			ProjectPath string `json:"projectPath"`
		} `json:"plugins"`
	}
	if json.Unmarshal(data, &file) != nil {
		return paths
	}
	for id, installs := range file.Plugins {
		for _, in := range installs {
			if applies(in.ProjectPath, session) {
				paths[id] = in.InstallPath
				break
			}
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
		if !slices.ContainsFunc(loaded, func(p Plugin) bool { return p.Matches(id) }) {
			missing = append(missing, id)
		}
	}
	return missing
}

// Line is the line of the brief: the loaded plugins with their versions. It is
// empty when there are none. Pass only the plugins the repository enables.
func Line(loaded []Plugin) string {
	if len(loaded) == 0 {
		return ""
	}
	names := make([]string, len(loaded))
	for i, p := range loaded {
		names[i] = p.Label()
	}
	return "Plugins loaded in this session: " + strings.Join(names, ", ") + ". Their skills hold the conventions of the repository."
}

// Enabling returns the loaded plugins that the repository enables.
func Enabling(enabled []string, loaded []Plugin) []Plugin {
	var out []Plugin
	for _, p := range loaded {
		if slices.ContainsFunc(enabled, p.Matches) {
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

// Matches compares the full ID unless the program only reports a name.
func (p Plugin) Matches(id string) bool {
	name, _, _ := strings.Cut(id, "@")
	return p.ID == id || p.ID == name
}

// Verify compares only active installations, using each program's native IDs.
func Verify(ctx context.Context, run checks.Exec, program, binary, dir string, required []string) (loaded []Plugin, missing []string, err error) {
	loaded, err = Inventory(ctx, run, program, binary, dir)
	if err != nil {
		return nil, nil, err
	}
	return loaded, Missing(required, loaded), nil
}
