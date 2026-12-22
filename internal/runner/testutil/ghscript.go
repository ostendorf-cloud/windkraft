// SPDX-License-Identifier: Elastic-2.0

package testutil

import (
	"fmt"
	"os"
)

// The fake gh and the tests open and replace the script through os.Root. On
// Windows, os.Open and os.Rename cannot replace a file while it is open, so a
// test that replaced the script while a fake gh read it failed with "Access is
// denied". os.Root allows it, if the reader and the writer both use it.

const ghScript = "state.json"

// OpenGHScript opens the script of the fake gh in dir for reading.
func OpenGHScript(dir string) (*os.File, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open the fake gh directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	return root.Open(ghScript)
}

// ReplaceGHScript writes data to the file tmp in dir and renames it over the
// script of the fake gh, so a reader never sees half a file.
func ReplaceGHScript(dir, tmp string, data []byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("open the fake gh directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	if err := root.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return root.Rename(tmp, ghScript)
}
