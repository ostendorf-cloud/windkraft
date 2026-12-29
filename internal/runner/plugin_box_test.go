// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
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
	market := t.TempDir()
	manifest := filepath.Join(market, ".claude-plugin", "marketplace.json")
	write(manifest, "catalog")
	write(filepath.Join(market, "private"), "outside")
	write(filepath.Join(home, ".codex", "config.toml"), "[marketplaces.m]\nsource_type = 'local'\nsource = '"+market+"'\n")
	if err := os.Mkdir(filepath.Join(home, "account"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, ".codex", "config.toml"), filepath.Join(home, "account", "config.toml")); err != nil {
		t.Fatal(err)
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
		if len(b.box.Mounts) != 5 {
			t.Fatalf("mounts %v", b.box.Mounts)
		}
		found := false
		for _, m := range b.box.Mounts {
			if m.Target == manifest {
				found = true
				if data, err := os.ReadFile(m.Source); err != nil || string(data) != "catalog" {
					t.Fatalf("catalog %q: %v", data, err)
				}
			}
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
		if !found {
			t.Fatal("missing local marketplace manifest")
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

// Claude Code loads no plugin without the manifest of its marketplace, and
// reports an error when the folder of the plugin is not beside it.
func TestPluginTreeKeepsMarketplaceManifests(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		root, prefix string
		all          bool
	}{{"plugins", "marketplaces", false}, {"plugins", "marketplaces", true}, {"marketplaces", "", false}} {
		dir := filepath.Join(t.TempDir(), tc.root)
		market := filepath.Join(dir, tc.prefix, "m")
		for _, name := range []string{".claude-plugin/marketplace.json", "one/skills/SKILL.md", ".git/config"} {
			file := filepath.Join(market, name)
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for name, target := range map[string]string{"linked": "one", "outside": t.TempDir()} {
			if err := os.Symlink(target, filepath.Join(market, name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, tc.prefix, "url.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		out := t.TempDir()
		if err := pluginTree(dir, out, []string{"one@m"}, tc.all); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]bool{
			"url.json": true, "m/.claude-plugin/marketplace.json": true, "m/one/skills": true, "m/linked/skills": true,
			"m/one/skills/SKILL.md": false, "m/.git": false, "m/outside": false,
		} {
			if _, err := os.Stat(filepath.Join(out, tc.prefix, name)); (err == nil) != want {
				t.Errorf("%s, all %t: %s: %v, want present %t", tc.root, tc.all, name, err, want)
			}
		}
	}
}

func TestLinkedPluginRoot(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		adapter     agent.Adapter
		root, skill string
	}{
		{agent.Claude{}, ".claude/plugins", "cache/m/one/1"},
		{agent.Codex{}, ".codex/plugins", "cache/m/one/1"},
		{agent.Antigravity{}, ".gemini/config", "plugins/one"},
	} {
		t.Run(string(tc.adapter.Type()), func(t *testing.T) {
			t.Parallel()
			home, work, dotfiles := t.TempDir(), t.TempDir(), t.TempDir()
			dir := filepath.Join(home, tc.root)
			payload := filepath.Join(dotfiles, tc.skill)
			for _, d := range []string{filepath.Dir(dir), payload, filepath.Join(work, ".claude")} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for name, content := range map[string]string{
				filepath.Join(work, ".claude", "settings.json"): `{"enabledPlugins":{"one@m":true}}`,
				filepath.Join(payload, "AGENTS.md"):             "rules",
			} {
				if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// An absolute link names the root as the program does, not its target.
			if err := os.Symlink(filepath.Join(dir, tc.skill, "AGENTS.md"), filepath.Join(payload, "CLAUDE.md")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(dotfiles, dir); err != nil {
				t.Fatal(err)
			}
			b := runBox{realHome: home}
			t.Cleanup(b.removePlugins)
			if err := b.pluginFiles(tc.adapter, func(string) string { return "" }, work, true); err != nil {
				t.Fatal(err)
			}
			m := b.box.Mounts[0]
			data, err := os.ReadFile(filepath.Join(m.Source, tc.skill, "CLAUDE.md"))
			if err != nil || string(data) != "rules" || m.Target != dir || m.Writable {
				t.Fatalf("plugin %q, mount %+v: %v", data, m, err)
			}
		})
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
	// Only the host changes after the snapshot. Inventory must still see
	// the intact copy and ignore a newly installed version on the host.
	if err := os.Rename(src, filepath.Join(dir, "late")); err != nil {
		t.Fatal(err)
	}
	list, err := json.Marshal([]map[string]any{
		{"id": "one@skills", "enabled": true, "installPath": src},
		{"id": "late@skills", "enabled": true, "installPath": filepath.Join(dir, "late")},
	})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(context.Context, string, ...string) (checks.Output, error) {
		return checks.Output{Stdout: string(list)}, nil
	}
	loaded, err := plugins.InventoryIn(t.Context(), exec, "claude", "claude", "", b.claudeTree)
	if err != nil || len(loaded) != 1 || loaded[0].ID != "one@skills" {
		t.Fatalf("boxed plugins %v: %v", loaded, err)
	}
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

func TestAntigravityManifestMatchesCopiedFolders(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "config")
	for _, name := range []string{"one", "two"} {
		if err := os.MkdirAll(filepath.Join(dir, "plugins", name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const manifest = "import_manifest.json"
	const data = `{"version":1,"imports":[{"name":"one","source":"claude-code"},{"name":"two"},{"name":"gone"}]}`
	if err := os.WriteFile(filepath.Join(dir, manifest), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		enabled []string
		all     bool
		want    string
	}{
		{"one", []string{"one@m"}, false, `{"imports":[{"name":"one","source":"claude-code"}],"version":1}`},
		{"none", nil, false, `{"imports":[],"version":1}`},
		{"without repository", nil, true, `{"imports":[{"name":"one","source":"claude-code"},{"name":"two"}],"version":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := t.TempDir()
			if err := pluginTree(dir, out, tc.enabled, tc.all); err != nil {
				t.Fatal(err)
			}
			got, err := fs.ReadFile(os.DirFS(out), manifest)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(got, &fields); err != nil {
				t.Fatal(err)
			}
			normalized, err := json.Marshal(fields)
			if err != nil || string(normalized) != tc.want {
				t.Fatalf("manifest %s, want %s (%v)", got, tc.want, err)
			}
		})
	}
}
