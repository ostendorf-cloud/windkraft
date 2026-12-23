// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package plugins_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
)

// An agent writes the worktree, and the runner reads its settings outside the box.
func TestEnabledFollowsNoLinkOutOfTheRepository(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(outside, []byte(`{"enabledPlugins":{"a@b":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, ".claude", "settings.json")); err != nil {
		t.Fatal(err)
	}
	if got, err := plugins.Enabled(repo); err == nil {
		t.Errorf("read %v through a link out of the repository", got)
	}
}
