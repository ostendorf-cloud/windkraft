// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// These tests use symbolic links and read-only folders as unix has them.

package workspace_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestALinkInPlaceOfTheTempRootIsNeverFollowed(t *testing.T) {
	t.Parallel()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	kept := filepath.Join(outside, "kept")
	if err := os.WriteFile(kept, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(ws.Root(), "tmp")
	if err := os.Symlink(outside, root); err != nil {
		t.Fatal(err)
	}
	if err := ws.SweepTempDirs(func() []uuid.UUID { return nil }); err != nil {
		t.Fatal(err)
	}
	dir, err := ws.CreateTempDir(uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(root); err != nil || !st.IsDir() {
		t.Errorf("the temp root is no folder: %v %v", st, err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("a file behind the link is gone: %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Errorf("something was made behind the link: %v", entries)
	}
	if filepath.Dir(dir) != root {
		t.Errorf("dir = %s", dir)
	}
}
