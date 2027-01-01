// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestWorkSavedPrintsALineForEachTaskDirectory(t *testing.T) {
	dir := t.TempDir()
	code, stdout, stderr := run(t, nil, "work-saved", "--work-dir", dir)
	if code != 0 || stdout != "" {
		t.Fatalf("without a task: code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	id := uuid.NewString()
	if err := os.MkdirAll(filepath.Join(dir, "tasks", id), 0o700); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = run(t, nil, "work-saved", "--work-dir", dir)
	if code != 0 {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
	var got workspace.TaskWork
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%q: %v", stdout, err)
	}
	if got.Task != id || got.State != workspace.WorkUnknown || got.Reason == "" {
		t.Errorf("a directory without a record = %+v", got)
	}
}

func TestWorkSavedFailsWhenItCannotListTheTasks(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tasks"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := run(t, nil, "work-saved", "--work-dir", dir)
	if code != 1 || stdout != "" || !strings.Contains(stderr, "error:") {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestWorkSavedNeedsABoxUnlessTheSettingsAllowNone(t *testing.T) {
	previous := newBoundary
	t.Cleanup(func() { newBoundary = previous })
	newBoundary = func() boundary.Boundary { return noBox{} }
	dir := t.TempDir()
	if code, _, stderr := run(t, nil, "work-saved", "--work-dir", dir); code != 1 || stderr == "" {
		t.Errorf("code %d, stderr %q", code, stderr)
	}
	if code, _, stderr := run(t, nil, "work-saved", "--work-dir", dir, "--allow-without-boundary"); code != 0 {
		t.Errorf("with the setting: code %d, stderr %q", code, stderr)
	}
}
