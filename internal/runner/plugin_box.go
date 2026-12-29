// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
)

// A fresh read-only tree covers any cache left in the task home. Never place
// its source under the writable home, even for an account that shares plugins.
func (b *runBox) pluginFiles(adapter agent.Adapter, getenv func(string) string, worktree string, hasRepository bool) error {
	boxed, ok := adapter.(agent.Boxed)
	if !ok {
		return nil
	}
	files := boxed.BoxFiles(b.realHome, getenv)
	if len(files.Plugins) == 0 {
		return nil
	}
	var enabled []string
	if hasRepository {
		// checkPlugins reports unreadable settings.
		enabled, _ = plugins.Enabled(worktree)
	}
	var err error
	b.pluginDir, err = os.MkdirTemp("", "windkraft-plugins-*")
	if err != nil {
		return err
	}
	for i, dir := range files.Plugins {
		target := filepath.Join(b.pluginDir, fmt.Sprint(i))
		if err := os.Mkdir(target, 0o700); err != nil {
			return err
		}
		source := dir
		if len(files.SharedPlugins) > 0 {
			source = files.SharedPlugins[i]
			b.box.Mounts = append(b.box.Mounts, boundary.Mount{Source: target, Target: source})
		}
		if adapter.Type() == "claude" {
			b.claudeTree = plugins.ClaudeTree{Roots: []string{source, dir}, Copy: target}
		}
		if err := pluginTree(source, target, enabled, !hasRepository); err != nil {
			return fmt.Errorf("prepare plugins in %s: %w", dir, err)
		}
		b.box.Mounts = append(b.box.Mounts, boundary.Mount{Source: target, Target: dir})
	}
	if files.CodexConfig != "" {
		for path, data := range plugins.CodexManifests(files.CodexConfig) {
			copyPath := filepath.Join(b.pluginDir, fmt.Sprintf("market-%d.json", len(b.box.Mounts)))
			if err := os.WriteFile(copyPath, data, 0o600); err != nil {
				return err
			}
			b.box.Mounts = append(b.box.Mounts, boundary.Mount{Source: copyPath, Target: path})
		}
	}
	return nil
}

func (b *runBox) removePlugins() {
	if b.pluginDir != "" {
		_ = os.RemoveAll(b.pluginDir)
	}
}

func pluginTree(dir, target string, enabled []string, all bool) error {
	// The root itself may be a link, for example into a folder of dotfiles.
	resolved, err := filepath.EvalSymlinks(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(resolved)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	out, err := os.OpenRoot(target)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		parts := strings.Split(path, "/")
		if !includePluginFile(filepath.Base(dir), parts, d.Type(), enabled, all) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return pluginLink(root, out, dir, parts)
		}
		dest := filepath.FromSlash(path)
		if d.IsDir() {
			return out.Mkdir(dest, 0o700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unexpected plugin file: %s", path)
		}
		data, err := root.ReadFile(filepath.FromSlash(path))
		if err != nil {
			return err
		}
		if path == "installed_plugins.json" && !all {
			data, err = selectedClaude(data, enabled)
			if err != nil {
				return err
			}
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		return out.WriteFile(dest, data, 0o600|st.Mode()&0o100)
	})
	if err != nil || filepath.Base(dir) != "config" {
		return err
	}
	return filterAntigravityManifest(out)
}

// Antigravity prunes missing imports on startup. Do this before mounting
// the copy read-only, even if the host itself had stale entries.
func filterAntigravityManifest(out *os.Root) error {
	const path = "import_manifest.json"
	data, err := out.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if fields["imports"] == nil {
		return nil
	}
	var imports []json.RawMessage
	if err := json.Unmarshal(fields["imports"], &imports); err != nil {
		return fmt.Errorf("read imports: %w", err)
	}
	entries, err := fs.ReadDir(out.FS(), "plugins")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	folders := make(map[string]bool, len(entries))
	for _, entry := range entries {
		folders[entry.Name()] = entry.IsDir()
	}
	kept := imports[:0]
	for _, entry := range imports {
		var plugin struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(entry, &plugin); err != nil {
			return fmt.Errorf("read import: %w", err)
		}
		if folders[plugin.Name] {
			kept = append(kept, entry)
		}
	}
	if len(kept) == len(imports) {
		return nil
	}
	fields["imports"], err = json.Marshal(kept)
	if err != nil {
		return err
	}
	data, err = json.Marshal(fields)
	if err != nil {
		return err
	}
	return out.WriteFile(path, data, 0o600)
}

// Keep links within a single installed payload or marketplace. Rebuild the
// relative path so any parent steps come before any other link the program
// could follow. dir is the root as the program names it.
func pluginLink(root, out *os.Root, dir string, parts []string) error {
	var depth int
	switch base := filepath.Base(dir); {
	case base == "marketplaces":
		depth = 1 // marketplace
	case base == "config" && parts[0] == "plugins", base != "config" && parts[0] == "marketplaces":
		depth = 2 // plugins/name or marketplaces/marketplace
	case base != "config" && parts[0] == "cache":
		depth = 4 // cache/marketplace/plugin/version
	default:
		return nil
	}
	if len(parts) <= depth {
		return nil
	}
	name := filepath.Join(parts...)
	link, err := root.Readlink(name)
	if err != nil {
		return err
	}
	base := filepath.Join(root.Name(), filepath.Join(parts[:depth]...))
	parent := filepath.Join(root.Name(), filepath.Dir(name))
	if !filepath.IsAbs(link) {
		link = filepath.Join(parent, link)
	} else if rel, err := filepath.Rel(dir, link); err == nil && filepath.IsLocal(rel) {
		link = filepath.Join(root.Name(), rel)
	}
	rel, err := filepath.Rel(base, link)
	if err != nil || !filepath.IsLocal(rel) {
		return nil
	}
	target, err := filepath.Rel(parent, link)
	if err != nil {
		return err
	}
	return out.Symlink(target, name)
}

func selectedClaude(data []byte, enabled []string) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	var installs map[string]json.RawMessage
	if err := json.Unmarshal(fields["plugins"], &installs); err != nil {
		return nil, err
	}
	for id := range installs {
		if !slices.Contains(enabled, id) {
			delete(installs, id)
		}
	}
	raw, err := json.Marshal(installs)
	if err != nil {
		return nil, err
	}
	fields["plugins"] = raw
	return json.Marshal(fields)
}

func includePluginFile(root string, p []string, mode fs.FileMode, enabled []string, all bool) bool {
	switch root {
	case "config": // Antigravity keeps its other settings beside plugins.
		if p[0] != "plugins" || len(p) < 2 || all {
			return true
		}
		return slices.ContainsFunc(enabled, func(id string) bool { name, _, _ := strings.Cut(id, "@"); return name == p[1] })
	case "marketplaces":
		return includeMarketplaceFile(p, mode)
	default:
		switch p[0] {
		case "installed_plugins.json", "known_marketplaces.json", "blocklist.json":
			return len(p) == 1
		case "cache":
			return len(p) < 3 || all || slices.Contains(enabled, p[2]+"@"+p[1])
		case "marketplaces":
			return len(p) == 1 || includeMarketplaceFile(p[1:], mode)
		}
		return false
	}
}

// Claude Code loads an installed plugin only with the manifest of its
// marketplace, and reports an error when the folder the manifest names is
// absent. Keep the folders without their files, which may be of a plugin the
// repository does not enable. A marketplace from a URL is a single file.
func includeMarketplaceFile(p []string, mode fs.FileMode) bool {
	name := p[len(p)-1]
	if mode&(fs.ModeDir|fs.ModeSymlink) != 0 {
		return name != ".git"
	}
	return name == "marketplace.json" || len(p) == 1 && filepath.Ext(name) == ".json"
}
