// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestAccountPluginMounts(t *testing.T) {
	t.Parallel()
	home, work := t.TempDir(), t.TempDir()
	write := func(name, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	settings := filepath.Join(work, ".claude", "settings.json")
	write(settings, `{"enabledPlugins":{"chosen@m":true,"other@m":false}}`)
	cache := filepath.Join(home, ".codex", "plugins", "cache", "m")
	for _, name := range []string{"chosen", "other"} {
		write(filepath.Join(cache, name, "1", "skill"), name)
	}
	for _, enabled := range []bool{true, false} {
		if !enabled {
			write(settings, `{"enabledPlugins":{"chosen@m":false}}`)
		}
		b := runBox{realHome: home}
		t.Cleanup(b.removePlugins)
		if err := b.pluginFiles(agent.Codex{Dir: filepath.Join(home, "account")}, func(string) string { return "" }, work); err != nil {
			t.Fatal(err)
		}
		if len(b.box.Mounts) != 4 {
			t.Fatalf("mounts %v", b.box.Mounts)
		}
		for _, m := range b.box.Mounts {
			if m.Writable {
				t.Fatal("writable plugin mount")
			}
			if filepath.Base(m.Target) != "plugins" {
				continue
			}
			tree, err := os.OpenRoot(m.Source)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = tree.Close() })
			for _, name := range []string{"chosen", "other"} {
				data, err := tree.ReadFile(filepath.Join("cache", "m", name, "1", "skill"))
				if enabled && name == "chosen" {
					if err != nil || string(data) != name {
						t.Fatalf("%s %v", data, err)
					}
				} else if !os.IsNotExist(err) {
					t.Fatalf("disabled plugin %q visible", name)
				}
			}
		}
	}
}

func TestPluginTreeFiltersConvertedPluginsAndRefusesLinks(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "config")
	for _, name := range []string{"one", "two"} {
		if err := os.MkdirAll(filepath.Join(dir, "plugins", name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	out := t.TempDir()
	if err := pluginTree(dir, out, []string{"one@market"}, false); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(out, "plugins"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "one" {
		t.Fatalf("converted plugins %v %v", entries, err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "plugins", "one", "alias")); err != nil {
		t.Fatal(err)
	}
	if err := pluginTree(dir, t.TempDir(), []string{"one@market"}, false); err == nil || !strings.Contains(err.Error(), "link in plugin tree") {
		t.Fatalf("alias: %v", err)
	}
}

func TestClaudePluginTreeFiltersInstallRecords(t *testing.T) {
	t.Parallel()
	data, err := selectedClaude([]byte(`{"version":2,"plugins":{"one@m":[{"version":"1"}],"other@m":[{"version":"2"}]}}`), []string{"one@m"})
	if err != nil || !strings.Contains(string(data), `"one@m"`) || strings.Contains(string(data), "other@m") {
		t.Fatalf("records %s %v", data, err)
	}
}
