// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// A fetch starts the maintenance of git. It must end before the fetch returns:
// detached, it goes on writing into the mirror outside the lock of the runner.
func TestMaintenanceOfTheMirrorEndsWithTheFetch(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	ws := newWorkspace(t)
	in := named(uuid.New(), 61, branchOf(61), false)
	p, err := ws.Prepare(context.Background(), in)
	if err != nil {
		t.Fatalf("Prepare of %s: %v", remote, err)
	}

	// The next fetch finds gc due.
	testutil.Git(t, p.Mirror, "config", "gc.auto", "1")
	// Without it git 2.56.1 packed nothing here.
	testutil.Git(t, p.Mirror, "config", "maintenance.strategy", "gc")
	// git estimates the number of loose objects from the folder objects/17, where
	// the ids of these contents belong.
	for _, content := range []string{"loose 134", "loose 331", "loose 1030"} {
		file := filepath.Join(t.TempDir(), "blob")
		write(t, file, content)
		testutil.Git(t, p.Mirror, "hash-object", "-w", "--no-filters", file)
	}
	loose, err := os.ReadDir(filepath.Join(p.Mirror, "objects", "17"))
	if err != nil || len(loose) < 3 {
		t.Fatalf("objects/17 holds %d files, error %v: gc is not due", len(loose), err)
	}
	// An older git gc that detaches sees this log and skips the work. One in the
	// foreground ignores it.
	write(t, filepath.Join(p.Mirror, "gc.log"), "an earlier gc failed\n")
	// The hook holds gc back, so that a detached one of a newer git has not
	// packed yet when Prepare returns.
	hooks := filepath.Join(p.Mirror, "hooks")
	if err := os.MkdirAll(hooks, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "pre-auto-gc"), []byte("#!/bin/sh\nsleep 1\n"), 0o700); err != nil { //nolint:gosec // git runs the hook
		t.Fatal(err)
	}

	packs := func() int {
		t.Helper()
		found, err := filepath.Glob(filepath.Join(p.Mirror, "objects", "pack", "*.pack"))
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}
	if n := packs(); n != 0 {
		t.Fatalf("the mirror has %d packs before the fetch: the test would prove nothing", n)
	}
	in.RunID = uuid.New()
	if _, err := ws.Prepare(context.Background(), in); err != nil {
		t.Fatalf("second Prepare: %v", err)
	}
	if packs() == 0 {
		t.Error("no pack when Prepare returned: the maintenance did not end with the fetch")
	}
}
