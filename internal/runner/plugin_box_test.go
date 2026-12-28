// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"os"
	"path/filepath"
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
			for _, name := range []string{"chosen", "other"} {
				data, err := os.ReadFile(filepath.Join(m.Source, "cache", "m", name, "1", "skill"))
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
