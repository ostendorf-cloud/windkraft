// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// One lock for each mise data folder: a box mounts the one of the repository,
// without a box all repositories share the one of the user.
func TestTheLockOfMiseInstallFollowsTheDataFolder(t *testing.T) {
	t.Parallel()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{o: Options{Workspace: ws}}
	task := func(repository string) uuid.UUID {
		id := uuid.New()
		dir, err := ws.TaskDir(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(`{"repository":"`+repository+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		return id
	}
	shop, sameShop, site := task("example__shop"), task("example__shop"), task("example__site")
	// Model lock contention without measuring how long the host schedules the test.
	synctest.Test(t, func(t *testing.T) {
		// free reports whether the lock of the second run is free while the first holds its own.
		free := func(boxed bool, first, second uuid.UUID) bool {
			unlock, err := r.lockInstall(first, boxed)(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			other, err := r.lockInstall(second, boxed)(short)
			if err != nil {
				return false
			}
			other()
			return true
		}
		if free(true, shop, sameShop) {
			t.Error("two runs of one repository in a box do not share a lock")
		}
		if !free(true, shop, site) {
			t.Error("two repositories in a box share a lock")
		}
		if free(false, shop, site) {
			t.Error("without a box two repositories do not share a lock")
		}
	})
	if r.lockInstall(uuid.New(), true) != nil {
		t.Error("a box without a known repository has no shared folder and needs no lock")
	}
}
