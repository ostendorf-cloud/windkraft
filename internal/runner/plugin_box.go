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
func (b *runBox) pluginFiles(adapter agent.Adapter, getenv func(string) string, worktree string) error {
	boxed, ok := adapter.(agent.Boxed)
	if !ok {
		return nil
	}
	files := boxed.BoxFiles(b.realHome, getenv)
	if len(files.Plugins) == 0 {
		return nil
	}
	enabled, err := plugins.Enabled(worktree)
	if err != nil {
		enabled = nil
	} // checkPlugins reports unreadable settings.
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
		if err := pluginTree(source, target, enabled, worktree == ""); err != nil {
			return fmt.Errorf("prepare plugins in %s: %w", dir, err)
		}
		b.box.Mounts = append(b.box.Mounts, boundary.Mount{Source: target, Target: dir})
	}
	return nil
}

func (b *runBox) removePlugins() {
	if b.pluginDir != "" {
		_ = os.RemoveAll(b.pluginDir)
	}
}

func pluginTree(dir, target string, enabled []string, all bool) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("plugin root must be a directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	out, err := os.OpenRoot(target)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	return fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		parts := strings.Split(path, "/")
		if !includePluginFile(filepath.Base(dir), parts, enabled, all) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("link in plugin tree: %s", path)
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

func includePluginFile(root string, p, enabled []string, all bool) bool {
	switch root {
	case "config": // Antigravity keeps its other settings beside plugins.
		if p[0] != "plugins" || len(p) < 2 || all {
			return true
		}
		return slices.ContainsFunc(enabled, func(id string) bool { name, _, _ := strings.Cut(id, "@"); return name == p[1] })
	case "marketplaces":
		return len(p) == 1 || len(p) == 2 && (p[1] == ".claude-plugin" || p[1] == ".agents") || len(p) == 3 && p[2] == "marketplace.json"
	default:
		switch p[0] {
		case "installed_plugins.json", "known_marketplaces.json", "blocklist.json":
			return len(p) == 1
		case "cache":
			return len(p) < 3 || all || slices.Contains(enabled, p[2]+"@"+p[1])
		}
		return false
	}
}
