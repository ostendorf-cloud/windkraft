// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// These tests start the fake agent in a pseudo terminal, which Windows does not offer.

package runner_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// tempDirOf is where the temporary folder of a run of the rig belongs.
func tempDirOf(g *rig, runID uuid.UUID) string {
	id := runID.String()
	return filepath.Join(g.ws.Root(), "tmp", id[len(id)-12:])
}

// checkTempDir asserts that the agent saw only its own hooks and socket and that the folder is gone.
func checkTempDir(t *testing.T, g *rig, runID uuid.UUID) {
	t.Helper()
	dir := tempDirOf(g, runID)
	out := g.srv.output(runID)
	for _, want := range []string{"tmpdir=" + dir, "claude-tmpdir=" + dir, "tmpdir-exists=true", "tmpdir-entries=hooks,push"} {
		if !strings.Contains(out, want+"\r\n") {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("the folder %s is still there: %v", dir, err)
	}
}

// writable lets the test remove read-only folders that a failing runner left behind.
func writable(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, _ error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0o700) //nolint:gosec // a folder of the test
			}
			return nil
		})
	})
}

func TestEachRunHasATemporaryFolderThatGoesWithIt(t *testing.T) {
	tests := []struct {
		name    string
		brief   string
		timeout int64
		stop    bool
	}{
		{name: "result", brief: "mode=ok\ntmp=write\n"},
		{name: "failure", brief: "mode=exit1\ntmp=write\n"},
		{name: "timeout", brief: "mode=hang\ntmp=write\n", timeout: 1},
		{name: "stop", brief: "mode=hang\ntmp=write\n", stop: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newRig(t)
			writable(t, g.ws.Root())
			start := newStart(tt.brief, func(s *wire.Start) {
				if tt.timeout > 0 {
					s.TimeoutSecs = tt.timeout
				}
			})
			g.start()
			g.srv.send(start)
			if tt.stop {
				g.srv.waitFor("the folder in use", func() bool {
					return strings.Contains(string(g.srv.received[start.RunID]), "tmpdir-entries=")
				})
				g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: start.RunID})
			}
			g.srv.waitFinished(start.RunID, 1)
			checkTempDir(t, g, start.RunID)
		})
	}
}

func TestALinkInTheTemporaryFolderIsRemovedAndItsTargetStays(t *testing.T) {
	g := newRig(t)
	target := t.TempDir()
	// A read-only folder next to the link makes the removal change modes.
	if err := os.Chmod(target, 0o500); err != nil { //nolint:gosec // a folder of the test
		t.Fatal(err)
	}
	writable(t, target)
	writable(t, g.ws.Root())
	start, _ := runOne(t, g, "mode=ok\ntmp=write\ntmplink="+target+"\n")
	checkTempDir(t, g, start.RunID)
	st, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o500 {
		t.Errorf("the mode of the target changed to %o", st.Mode().Perm())
	}
}

func TestLeftoverTemporaryFoldersGoAtTheStartAndBeforeARun(t *testing.T) {
	g := newRig(t)
	leave := func(name string) string {
		dir := filepath.Join(g.ws.Root(), "tmp", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	atStart := leave("atstart")
	g.start()
	g.srv.waitConns(1)
	if _, err := os.Lstat(atStart); !os.IsNotExist(err) {
		t.Errorf("a leftover stayed at the start: %v", err)
	}

	live := newStart("mode=hang\n")
	g.srv.send(live)
	g.srv.waitFor("the first run", func() bool {
		return strings.Contains(string(g.srv.received[live.RunID]), "tmpdir-entries=")
	})
	beforeRun := leave("beforerun")
	// Two tasks cannot have their worktrees on one branch.
	second := newStart("mode=ok\n", func(s *wire.Start) { s.TaskNumber, s.Branch = 8, "windkraft/8" })
	g.srv.send(second)
	if fin := g.srv.waitFinished(second.RunID, 1); fin.Error != nil {
		t.Fatalf("the second run failed: %s", *fin.Error)
	}
	if _, err := os.Lstat(beforeRun); !os.IsNotExist(err) {
		t.Errorf("a leftover stayed before a run: %v", err)
	}
	if _, err := os.Stat(tempDirOf(g, live.RunID)); err != nil {
		t.Errorf("the folder of the live run is gone: %v", err)
	}
	g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: live.RunID})
	g.srv.waitFinished(live.RunID, 1)
}

func TestDirectPushWithLongWorkDirectory(t *testing.T) {
	ws, err := workspace.New(filepath.Join(t.TempDir(), strings.Repeat("w", 125)))
	if err != nil {
		t.Fatal(err)
	}
	g := newRig(t, func(o *runner.Options) { o.Workspace = ws })
	start, fin := runOne(t, g, "mode=direct_push\n")
	got := g.srv.confirmsOf(start.TaskID)
	if fin.Error != nil || fin.Result == nil || len(got) != 1 || fin.VerifiedPush != got[0].Commit {
		t.Fatalf("finished %+v, confirmations %+v, output %s", fin, got, g.srv.output(start.RunID))
	}
	if _, err := os.Stat(tempDirOf(g, start.RunID)); !os.IsNotExist(err) {
		t.Fatalf("temporary directory remains: %v", err)
	}
}
