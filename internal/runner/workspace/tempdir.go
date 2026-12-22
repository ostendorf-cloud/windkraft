// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// tempName is the folder below the work directory that holds the temporary folders of the runs.
// The runner owns it: a sweep removes everything in it that belongs to no live run.
const tempName = "tmp"

// tempEntry is the name of the temporary folder of a run: the last 12 hex digits of its ID. The
// first digits of a UUIDv7 are a timestamp and can collide. The name is short, because programs
// put unix sockets below it.
func tempEntry(runID uuid.UUID) string {
	s := runID.String()
	return s[len(s)-12:]
}

// TempDir is the path of the temporary folder of a run.
func (w *Workspace) TempDir(runID uuid.UUID) (string, error) {
	return SafeJoin(w.root, tempName, tempEntry(runID))
}

// CreateTempDir makes an empty temporary folder for a run and returns its path.
func (w *Workspace) CreateTempDir(runID uuid.UUID) (string, error) {
	dir, err := w.TempDir(runID)
	if err != nil {
		return "", err
	}
	parent := filepath.Dir(dir)
	// A run can replace the folder with a link: nothing is ever made behind it.
	if st, err := os.Lstat(parent); err == nil && !st.IsDir() {
		if err := os.Remove(parent); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	if err := removeTree(dir); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// RemoveTempDir removes the temporary folder of a run.
func (w *Workspace) RemoveTempDir(runID uuid.UUID) error {
	dir, err := w.TempDir(runID)
	if err != nil {
		return err
	}
	return removeTree(dir)
}

// SweepTempDirs removes every temporary folder that belongs to none of the live runs. It reads the
// folder before it asks for the live runs: a run that is known before its folder exists can then
// never lose it.
func (w *Workspace) SweepTempDirs(live func() []uuid.UUID) error {
	parent := filepath.Join(w.root, tempName)
	if st, err := os.Lstat(parent); errors.Is(err, fs.ErrNotExist) || err == nil && !st.IsDir() {
		return nil // nothing to sweep, and a link is never followed
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return fmt.Errorf("read the temporary folders: %w", err)
	}
	if len(entries) == 0 {
		return nil
	}
	keep := map[string]bool{}
	for _, id := range live() {
		keep[tempEntry(id)] = true
	}
	var errs []error
	for _, e := range entries {
		if !keep[e.Name()] {
			errs = append(errs, removeTree(filepath.Join(parent, e.Name())))
		}
	}
	return errors.Join(errs...)
}

// removeTree removes a path and everything below it. A Go module cache is read-only, so after a
// failure the folders are made writable and the removal runs again. A symbolic link is never
// followed, neither for the mode nor for the removal.
func removeTree(path string) error {
	if err := os.RemoveAll(path); err == nil {
		return nil
	}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, _ error) error {
		if d != nil && d.IsDir() { // a link to a folder is no folder here
			_ = os.Chmod(p, 0o700) //nolint:gosec // a folder of the runner user that is removed next
		}
		return nil
	})
	return os.RemoveAll(path)
}
