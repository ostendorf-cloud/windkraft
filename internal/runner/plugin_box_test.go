// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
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
		if err := b.pluginFiles(agent.Codex{Dir: filepath.Join(home, "account")}, func(string) string { return "" }, work, true); err != nil {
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

func TestPluginTreeFiltersConvertedPluginsAndOmitsExternalLinks(t *testing.T) {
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
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "skills")); err != nil {
		t.Fatal(err)
	}
	out = t.TempDir()
	if err := pluginTree(dir, out, []string{"one@market"}, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"skills", "plugins/one/alias"} {
		if _, err := os.Lstat(filepath.Join(out, name)); !os.IsNotExist(err) {
			t.Fatalf("external link %s: %v", name, err)
		}
	}
}

func TestClaudePluginTreeFiltersInstallRecords(t *testing.T) {
	t.Parallel()
	data, err := selectedClaude([]byte(`{"version":2,"plugins":{"one@m":[{"version":"1"}],"other@m":[{"version":"2"}]}}`), []string{"one@m"})
	if err != nil || !strings.Contains(string(data), `"one@m"`) || strings.Contains(string(data), "other@m") {
		t.Fatalf("records %s %v", data, err)
	}
}

func TestScratchBoxKeepsHostPlugins(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws.Environ = func() []string { return []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")} }
	r, err := New(Options{Workspace: ws, Boundary: boxedHost{}, GitHubToken: func(context.Context) (string, error) { return "", nil }})
	if err != nil {
		t.Fatal(err)
	}
	start := &wire.Start{InitiativeID: uuid.New(), RunID: uuid.New()}
	prep, err := ws.PrepareScratch(start.InitiativeID, start.RunID, "brief")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".claude", "plugins")
	payload := filepath.Join("cache", "skills", "one", "1")
	src := filepath.Join(dir, payload)
	if err := os.MkdirAll(src, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "AGENTS.md"), []byte("rules"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"CLAUDE.md": "AGENTS.md", "outside": "../other"} {
		if err := os.Symlink(target, filepath.Join(src, name)); err != nil {
			t.Fatal(err)
		}
	}
	u := newRun(start.RunID, uuid.Nil, uuid.New(), 0, 1<<20, r.log)
	b, err := r.newRunBox(t.Context(), u, start, agent.Claude{}, prep)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.closeBox(u, b) })
	for _, m := range b.box.Mounts {
		if m.Target != dir {
			continue
		}
		tree, err := os.OpenRoot(m.Source)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tree.Close() })
		data, err := tree.ReadFile(filepath.Join(payload, "CLAUDE.md"))
		if err != nil || string(data) != "rules" || m.Writable {
			t.Fatalf("scratch plugin %q, writable %t: %v", data, m.Writable, err)
		}
		if _, err := tree.Lstat(filepath.Join(payload, "outside")); !os.IsNotExist(err) {
			t.Fatalf("external alias: %v", err)
		}
		return
	}
	t.Fatal("missing host plugins")
}
