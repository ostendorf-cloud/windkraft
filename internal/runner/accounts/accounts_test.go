// SPDX-License-Identifier: Elastic-2.0

package accounts_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/accounts"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // a file of the test
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPrepareLinksWhatTheAccountsShare(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"shared":true}`)
	write(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), `{}`)
	write(t, filepath.Join(home, ".claude", ".credentials.json"), `{"of":"the default login"}`)

	dir, warnings, err := accounts.Prepare(home, gen.Claude, "work-2", "/srv/work")
	if err != nil || len(warnings) != 0 {
		t.Fatal(err, warnings)
	}
	if want := filepath.Join(home, ".windkraft-accounts", "claude", "work-2"); dir != want {
		t.Fatalf("dir = %s, want %s", dir, want)
	}
	for _, name := range []string{"settings.json", "plugins"} {
		if target, err := os.Readlink(filepath.Join(dir, name)); err != nil || target != filepath.Join(home, ".claude", name) {
			t.Errorf("%s = %s, %v", name, target, err)
		}
	}
	for _, name := range []string{".credentials.json", "CLAUDE.md"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s must not be there", name)
		}
	}
	var state struct {
		Done     bool `json:"hasCompletedOnboarding"`
		Projects map[string]struct {
			Trusted bool `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(dir, ".claude.json"))), &state); err != nil || !state.Done || !state.Projects["/srv/work"].Trusted {
		t.Fatalf("state = %+v, %v", state, err)
	}
}

func TestPrepareKeepsWhatTheAccountHas(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"shared":true}`)
	dir := filepath.Join(home, ".windkraft-accounts", "claude", "work-2")
	write(t, filepath.Join(dir, "settings.json"), `{"own":true}`)
	write(t, filepath.Join(dir, ".claude.json"), `{"theme":"dark","projects":{"/other":{"hasTrustDialogAccepted":true}}}`)

	_, warnings, err := accounts.Prepare(home, gen.Claude, "work-2", "/srv/work")
	if err != nil || len(warnings) != 1 {
		t.Fatalf("warnings = %v, %v", warnings, err)
	}
	if got := read(t, filepath.Join(dir, "settings.json")); got != `{"own":true}` {
		t.Errorf("settings = %s", got)
	}
	var state map[string]any
	if err := json.Unmarshal([]byte(read(t, filepath.Join(dir, ".claude.json"))), &state); err != nil {
		t.Fatal(err)
	}
	if projects, _ := state["projects"].(map[string]any); state["theme"] != "dark" || len(projects) != 2 {
		t.Errorf("state = %v", state)
	}
}

func TestPrepareRefusesANameOrAPathThatLeavesTheRoot(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	for _, login := range []string{"", "..", "../x", "a/b", ".hidden", "Upper"} {
		if _, _, err := accounts.Prepare(home, gen.Codex, login, ""); err == nil {
			t.Errorf("%q was accepted", login)
		}
	}
	if _, _, err := accounts.Prepare(home, gen.Antigravity, "work-2", ""); err == nil {
		t.Error("a program with one login was accepted")
	}
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".windkraft-accounts", "codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, ".windkraft-accounts", "codex", "work-2")); err != nil {
		t.Skip("no symlinks here")
	}
	if _, _, err := accounts.Prepare(home, gen.Codex, "work-2", ""); err == nil {
		t.Error("a link that leaves the root was accepted")
	}
	if _, err := accounts.PluginView(home, gen.Codex, "work-2", t.TempDir()); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("view accepted link: %v", err)
	}
	if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
	if _, err := accounts.PluginView(home, gen.Codex, "absent", t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestAValidNameIsItsFolder(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"work-2", "a.b", "a..b", "a...", "0_"} {
		got, err := accounts.Path("/home/x", gen.Codex, name)
		if want := filepath.Join("/home/x", accounts.Dir, "codex", name); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", name, got, err, want)
		}
	}
}

func TestCodexPluginsAfterLateInstall(t *testing.T) {
	t.Parallel()
	for _, entry := range []string{"", "unknown", "cache/openai-curated-remote/pages/1/personal", "link"} {
		t.Run(entry, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			dir, _, err := accounts.Prepare(home, gen.Codex, "work", "")
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "plugins")
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, "auth.json"), "keep")
			write(t, filepath.Join(home, ".codex", "plugins", "shared"), "installed")
			switch entry {
			case "":
			case "link":
				if err := os.Symlink(home, filepath.Join(path, entry)); err != nil {
					t.Fatal(err)
				}
			default:
				write(t, filepath.Join(path, entry), "keep")
			}
			for range 2 {
				_, warnings, err := accounts.Prepare(home, gen.Codex, "work", "")
				if err != nil || read(t, filepath.Join(dir, "auth.json")) != "keep" {
					t.Fatal(err)
				}
				if entry == "" {
					if len(warnings) != 0 || read(t, filepath.Join(path, "shared")) != "installed" {
						t.Fatal(warnings)
					}
				} else {
					if len(warnings) != 1 || !strings.Contains(warnings[0], path) {
						t.Fatal(warnings)
					}
					if _, err := os.Lstat(filepath.Join(path, entry)); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func TestConcurrentCodexPreparation(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir, _, err := accounts.Prepare(home, gen.Codex, "work", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "plugins"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "auth.json"), "keep")
	write(t, filepath.Join(home, ".codex", "plugins", "shared"), "installed")
	var group sync.WaitGroup
	start := make(chan struct{})
	for range 8 {
		group.Go(func() {
			<-start
			_, warnings, err := accounts.Prepare(home, gen.Codex, "work", "")
			if err != nil || len(warnings) != 0 {
				t.Error(warnings, err)
			}
		})
	}
	close(start)
	group.Wait()
	if read(t, filepath.Join(dir, "auth.json")) != "keep" || read(t, filepath.Join(dir, "plugins", "shared")) != "installed" {
		t.Fatal("unexpected account contents")
	}
}
