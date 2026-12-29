// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// Codex fills its cache without the links of a plugin.
func TestCodexDiffIgnoresOnlyLinksOfTheCheckout(t *testing.T) {
	t.Parallel()
	write := func(t *testing.T, file, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, cache string)
		same   bool
	}{
		{"fresh install", func(*testing.T, string) {}, true},
		{"changed file", func(t *testing.T, cache string) { t.Helper(); write(t, filepath.Join(cache, "AGENTS.md"), "old") }, false},
		{"extra file", func(t *testing.T, cache string) { t.Helper(); write(t, filepath.Join(cache, "extra"), "") }, false},
		{"missing file", func(t *testing.T, cache string) {
			t.Helper()
			if err := os.Remove(filepath.Join(cache, "docs", "a")); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"link in the cache", func(t *testing.T, cache string) {
			t.Helper()
			if err := os.Symlink("AGENTS.md", filepath.Join(cache, "CLAUDE.md")); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checkout, cache := t.TempDir(), t.TempDir()
			for _, dir := range []string{checkout, cache} {
				write(t, filepath.Join(dir, "AGENTS.md"), "rules")
				write(t, filepath.Join(dir, "docs", "a"), "a")
			}
			write(t, filepath.Join(checkout, ".git", "HEAD"), "")
			for name, target := range map[string]string{"CLAUDE.md": "AGENTS.md", "linked": "docs", "docs/gone": "none"} {
				if err := os.Symlink(target, filepath.Join(checkout, name)); err != nil {
					t.Fatal(err)
				}
			}
			tc.change(t, cache)
			out, err := exec.CommandContext(t.Context(), "sh", "-c", setup.CodexDiff(checkout, cache)).CombinedOutput() //nolint:gosec // The command of the setup on files of the test.
			if (err == nil) != tc.same {
				t.Fatalf("same %t, want %t: %s", err == nil, tc.same, out)
			}
		})
	}
}
