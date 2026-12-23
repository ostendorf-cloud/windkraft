// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// A fetch starts the maintenance of git. It must end before the fetch returns:
// detached, it goes on writing into the mirror outside the lock of the runner.
func TestMaintenanceOfTheMirrorEndsWithTheFetch(t *testing.T) {
	remote := testutil.GitRemote(t, "example", "shop")
	ws := newWorkspace(t)
	trace := filepath.Join(t.TempDir(), "trace")
	environ := ws.BaseEnv()
	ws.Environ = func() []string { return append(environ, "GIT_TRACE="+trace) }
	in := named(uuid.New(), 61, branchOf(61), false)
	p, err := ws.Prepare(context.Background(), in)
	if err != nil {
		t.Fatalf("Prepare of %s: %v", remote, err)
	}
	// The next run fetches the commit of the task from its clone too.
	write(t, filepath.Join(p.Worktree, "work.txt"), "work")
	testutil.Git(t, p.Worktree, "add", "work.txt")
	testutil.Git(t, p.Worktree, "commit", "--quiet", "-m", "feat: work")
	in.RunID = uuid.New()
	if _, err := ws.Prepare(context.Background(), in); err != nil {
		t.Fatalf("second Prepare: %v", err)
	}

	data, err := os.ReadFile(trace) //nolint:gosec // a file of the test
	if err != nil {
		t.Fatal(err)
	}
	started := 0
	for line := range strings.Lines(string(data)) {
		if !strings.Contains(line, "run_command: git maintenance run") {
			continue
		}
		started++
		if !strings.Contains(line, "--no-detach") {
			t.Errorf("maintenance goes on after the fetch: %s", strings.TrimSpace(line))
		}
	}
	// Both fetches of the first run and the second, and the one from the clone.
	if started < 3 {
		t.Errorf("the trace shows %d starts of maintenance: the test proves nothing", started)
	}
}
