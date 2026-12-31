// SPDX-License-Identifier: Elastic-2.0

package accounts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreOriginalPluginDirectory(t *testing.T) {
	t.Parallel()
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{true: "link failure", false: "concurrent addition"}[failure], func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			local := filepath.Join(dir, "plugins")
			auth := filepath.Join(dir, "auth.json")
			if err := os.WriteFile(auth, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(local, 0o750); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(local)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = root.Close() })
			before, err := os.Stat(local)
			if err != nil {
				t.Fatal(err)
			}
			handled, err := replaceEmpty(t.TempDir(), local, func(target, path string) error {
				if failure {
					return os.ErrPermission
				}
				if err := root.WriteFile("personal", []byte("added"), 0o600); err != nil {
					t.Fatal(err)
				}
				return os.Symlink(target, path)
			})
			if handled || failure != errors.Is(err, os.ErrPermission) || !failure && err != nil {
				t.Fatalf("handled %v: %v", handled, err)
			}
			if after, err := os.Stat(local); err != nil || !os.SameFile(before, after) {
				t.Fatal("original directory lost", err)
			}
			if data, err := fs.ReadFile(os.DirFS(dir), "auth.json"); err != nil || string(data) != "keep" {
				t.Fatal("login changed", err)
			}
			if !failure {
				if data, err := fs.ReadFile(os.DirFS(dir), "plugins/personal"); err != nil || string(data) != "added" {
					t.Fatal("addition lost", err)
				}
			}
		})
	}
}
