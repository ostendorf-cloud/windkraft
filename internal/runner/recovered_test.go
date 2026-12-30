// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// recovered runs one agent, stops the runner as if it had ended before the frame
// of the run was kept, and lets a second runner on the same workspace recover
// the run. change may edit what the run kept in run.json. It returns the frame
// of the run and the frame of the recovery.
func recovered(t *testing.T, g *rig, brief string, change func(meta map[string]any), opts ...startOption) (first, second wire.Finished) {
	t.Helper()
	start, first := runOne(t, g, brief, opts...)
	dir := stopAndForget(t, g, start)
	if change != nil {
		meta := readMeta(t, dir)
		change(meta)
		if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(mustJSON(meta)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	next := newRig(t, func(o *runner.Options) { o.Workspace = g.ws })
	next.start()
	return first, next.srv.waitFinished(start.RunID, 1)
}

// stopAndForget stops the runner and removes the frame it kept of a run, as if
// its process had ended before that. It returns the directory of the run.
func stopAndForget(t *testing.T, g *rig, start wire.Start) string {
	t.Helper()
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
	dir := mustRunDir(t, g, start)
	if err := os.Remove(filepath.Join(dir, "finished.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "acked")); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return dir
}

func readMeta(t *testing.T, dir string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "run.json")) //nolint:gosec // a path of the test
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatal(err)
	}
	return meta
}

// The test stays serial: FakeGH sets the environment.
func TestARecoveredRunChecksThePullRequestTitle(t *testing.T) {
	tests := []struct {
		name      string
		title     string
		renamed   bool
		change    func(meta map[string]any)
		wantError string
	}{
		{name: "renamed repository", title: "feat: x", renamed: true},
		{name: "a good title passes", title: "feat: x"},
		{name: "a title with a task number drops the result", title: "feat: x (#584)", wantError: `never holds "#<digits>"`},
		{
			name: "no repository address drops a result that names a pull request", title: "feat: x",
			change:    func(meta map[string]any) { delete(meta, "repository_url") },
			wantError: "the pull request of the result does not count",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The title is good during the run, so only the recovery can drop the result.
			result := openedResult
			initial, recovery := titleScript("feat: x"), titleScript(tt.title)
			if tt.renamed {
				result = renamedResult
				initial = renameScript("feat: x")
				recovery = renameScript(tt.title)
			}
			gh := testutil.FakeGH(t, initial, true)
			agentDir := t.TempDir()
			queue := mustJSON([]map[string]string{{"mode": "ok", "result": result}})
			if err := os.WriteFile(filepath.Join(agentDir, "queue.json"), []byte(queue), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FAKE_AGENT_DIR", agentDir)
			_, fin := recovered(t, newRig(t), "mode=ok\n", func(meta map[string]any) {
				testutil.WriteGHScript(t, gh, recovery)
				if tt.change != nil {
					tt.change(meta)
				}
			})
			if tt.wantError == "" {
				if tt.renamed && (fin.Result == nil || !strings.Contains(*fin.Result, "example/shop/pull/7")) {
					t.Fatal("missing project address after recovery")
				}
				if fin.Result == nil || fin.Error != nil {
					t.Fatalf("got result %v, error %v, want the result", fin.Result, fin.Error)
				}
				return
			}
			if fin.Result != nil || fin.Error == nil || !strings.Contains(*fin.Error, tt.wantError) {
				t.Fatalf("got result %v, error %v, want %q", fin.Result, fin.Error, tt.wantError)
			}
			if fin.Interrupted {
				t.Error("interrupted = true, want a failure of the run")
			}
			if fin.MovedTipPushed == nil || !*fin.MovedTipPushed {
				t.Errorf("moved_tip_pushed = %s, want true", optionalBool(fin.MovedTipPushed))
			}
		})
	}
}

func titleScript(title string) ghScript {
	return testutil.WithGHDefaults(ghScript{View: []ghStep{{Stdout: mustJSON(map[string]string{"title": title})}}})
}

func TestARecoveredRunIdentifiesTheDiff(t *testing.T) {
	t.Parallel()
	first, fin := recovered(t, newRig(t), "mode=ok\n", nil)
	if first.DiffIdentity == nil || !reflect.DeepEqual(fin.DiffIdentity, first.DiffIdentity) {
		t.Errorf("diff_identity = %+v, want %+v", fin.DiffIdentity, first.DiffIdentity)
	}
}

// The push of a run can hide that the tip moved, so what the run kept counts.
func TestARecoveredRunKeepsThatTheTipMoved(t *testing.T) {
	t.Parallel()
	_, fin := recovered(t, newRig(t), "mode=ok_no_commit\n", func(meta map[string]any) { meta["branch_moved"] = true })
	if fin.BranchMoved == nil || !*fin.BranchMoved {
		t.Errorf("branch_moved = %s, want true", optionalBool(fin.BranchMoved))
	}
}

func TestARecoveredRunKeepsItsTimeout(t *testing.T) {
	t.Parallel()
	_, fin := recovered(t, newRig(t), "mode=hang\n", nil, func(s *wire.Start) { s.TimeoutSecs = 1 })
	if !fin.TimedOut || fin.Interrupted {
		t.Errorf("timed_out = %v, interrupted = %v, want true and false", fin.TimedOut, fin.Interrupted)
	}
}

func TestARecoveredRunWithAResultSaysThatItTimedOutAndWasStopped(t *testing.T) {
	t.Parallel()
	_, fin := recovered(t, newRig(t), "mode=ok\n", func(meta map[string]any) {
		meta["timed_out"], meta["stopped"] = true, true
	})
	if !fin.TimedOut || !fin.Stopped || fin.Result == nil {
		t.Errorf("finished = %+v, want the result with timed_out and stopped", fin)
	}
}

// What a second recovery needs is in run.json after the end of a run.
func TestARunKeepsHowItEnded(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, _ := runOne(t, g, "mode=ok\n")
	meta := readMeta(t, mustRunDir(t, g, start))
	if meta["branch_moved"] != true || meta["repository_url"] != start.RepositoryURL {
		t.Errorf("run.json = %v, want branch_moved and repository_url", meta)
	}
}

// A shutdown in the middle of the title check is no answer about the title: the
// next start recovers the run again.
func TestAShutdownDuringTheTitleCheckOfARecoveryKeepsNoFrame(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, _ := runOne(t, g, "mode=ok\n")
	dir := stopAndForget(t, g, start)
	if err := os.WriteFile(filepath.Join(dir, "out", "result.json"), []byte(openedResult), 0o600); err != nil {
		t.Fatal(err)
	}
	asked := make(chan struct{}, 1)
	next := newRig(t, func(o *runner.Options) {
		o.Workspace = g.ws
		o.Checker = &checks.Checker{Exec: func(ctx context.Context, _ string, _ ...string) (checks.Output, error) {
			asked <- struct{}{}
			<-ctx.Done()
			return checks.Output{}, ctx.Err()
		}}
	})
	next.start()
	select {
	case <-asked:
	case <-time.After(20 * time.Second):
		t.Fatal("the recovery did not read the title")
	}
	if err := next.stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "finished.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("finished.json: %v, want none", err)
	}
}

func TestRecoveredReading(t *testing.T) {
	t.Parallel()
	first, again := recovered(t, newRig(t), "mode=ok_no_commit\n", nil, func(f *wire.Start) { f.Sections = map[string]int64{"task": int64(len(f.Brief))} })
	if first.Context == nil || again.Context == nil || first.Context.Reading == nil || first.Context.Reading.Sections["task"] == 0 || !reflect.DeepEqual(first.Context.Reading, again.Context.Reading) {
		t.Fatalf("context before %v after %v", first.Context, again.Context)
	}
}
