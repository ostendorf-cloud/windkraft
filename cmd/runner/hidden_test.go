// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A token file may be a link to a file elsewhere: the box hides what it names.
func TestATokenFileThatIsALinkIsHiddenItself(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	conf := filepath.Join(dir, "conf")
	if err := os.Mkdir(conf, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(conf, "token")
	if err := os.Symlink(filepath.Join(dir, "secret"), token); err != nil {
		t.Fatal(err)
	}
	if got := hidden([]string{token}); !slices.Equal(got, []string{conf, token}) {
		t.Errorf("hidden = %v", got)
	}
}
