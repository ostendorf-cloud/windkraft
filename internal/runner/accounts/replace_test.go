// SPDX-License-Identifier: Elastic-2.0

package accounts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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
			before, err := os.Stat(local)
			if err != nil {
				t.Fatal(err)
			}
			handled, err := replaceEmpty(t.TempDir(), local, func(target, path string) error {
				if failure {
					return os.ErrPermission
				}
				// Windows refuses to rename a directory that is open, so the addition goes in by path.
				saved, err := filepath.Glob(filepath.Join(dir, ".plugins-*", "original"))
				if err != nil || len(saved) != 1 {
					t.Fatalf("staged directories %v: %v", saved, err)
				}
				if err := os.WriteFile(filepath.Join(saved[0], "personal"), []byte("added"), 0o600); err != nil {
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

func TestRollbackPreservesReplacementAfterInspection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stage := filepath.Join(dir, "stage")
	local := filepath.Join(dir, "plugins")
	target := t.TempDir()
	saved := filepath.Join(stage, "original")
	if err := os.MkdirAll(saved, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(saved, "personal"), []byte("added"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, local); err != nil {
		t.Fatal(err)
	}
	link, err := os.Lstat(local)
	if err != nil || link.Mode()&os.ModeSymlink == 0 {
		t.Fatal("inspect link", err)
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := removeSharedLink(local, stage, target, link); err == nil || !strings.Contains(err.Error(), "link changed") {
		t.Error("rollback accepted a changed link")
	}
	for name, want := range map[string]string{"plugins": "replacement", "stage/original/personal": "added"} {
		if data, err := fs.ReadFile(os.DirFS(dir), name); err != nil || string(data) != want {
			t.Errorf("%s lost: %v", name, err)
		}
	}
}
