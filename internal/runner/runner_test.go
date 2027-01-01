// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// These tests start the fake agent in a pseudo terminal, which Windows does not offer.

package runner_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func workspacePrepare(task uuid.UUID) workspace.PrepareInput {
	return workspace.PrepareInput{
		TaskID: task, RunID: uuid.New(), TaskNumber: 3, Branch: "windkraft/3", RepositoryURL: "https://github.com/example/shop",
		DefaultBranch: "main", Brief: "x",
	}
}

func runOne(t *testing.T, g *rig, brief string, opts ...startOption) (wire.Start, wire.Finished) {
	t.Helper()
	start := newStart(brief, opts...)
	g.start()
	g.srv.send(start)
	return start, g.srv.waitFinished(start.RunID, 1)
}

func remoteBranches(g *rig) string {
	g.t.Helper()
	return g.git(g.remote, "branch", "--list", "windkraft/*")
}

func TestHello(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) {
		o.HostProblems = func(context.Context) []string { return []string{"gh is not logged in"} }
	})
	taskID := uuid.New()
	if _, err := g.ws.Prepare(context.Background(), workspacePrepare(taskID)); err != nil {
		t.Fatal(err)
	}
	g.start()
	g.srv.waitConns(1)
	h := g.srv.current().hello
	if h.Type != "hello" || h.Protocol != wire.Protocol || h.Version != "0.0.1-test" {
		t.Fatalf("unexpected hello %+v", h)
	}
	if !slices.Equal(h.AgentTypes, []gen.AgentType{gen.Claude}) || !slices.Equal(h.Problems, []string{"gh is not logged in"}) {
		t.Fatalf("agent types or problems wrong: %+v", h)
	}
	if !slices.Contains(h.Workspaces, taskID) || h.Runs == nil || h.Checks == nil {
		t.Fatalf("workspaces or empty lists wrong: %+v", h)
	}
	g.srv.waitFor("a heartbeat", func() bool { return g.srv.heartbeats > 0 })
}

func TestRunSuccess(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\n")
	g.srv.waitFor("started", func() bool { return g.srv.started[start.RunID] == 1 })

	if fin.ExitCode == nil || *fin.ExitCode != 0 || fin.TimedOut || fin.Stopped || fin.UsageLimit || fin.Error != nil {
		t.Fatalf("unexpected finished frame %+v", fin)
	}
	if fin.Result == nil {
		t.Fatal("no result")
	}
	var res struct{ Outcome, Comment string }
	if err := json.Unmarshal([]byte(*fin.Result), &res); err != nil || res.Outcome != "done" {
		t.Fatalf("result %q: %v", *fin.Result, err)
	}

	out := g.srv.output(start.RunID)
	if int64(len(out)) != fin.OutputSize {
		t.Fatalf("output %d bytes, finished says %d", len(out), fin.OutputSize)
	}
	worktree, _ := g.ws.WorktreeDir(start.TaskID)
	if resolved, err := filepath.EvalSymlinks(worktree); err == nil {
		worktree = resolved
	}
	for _, want := range []string{"agent start mode=ok", "cwd=" + worktree, "--model sonnet", "--resume=false", "runner-env-leak=false"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret-token-of-the-runner") || strings.Contains(out, testToken) {
		t.Error("a token reached the agent")
	}
	brief, err := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md"))
	if err != nil || string(brief) != g.expectedBrief() {
		t.Fatalf("brief %q %v", brief, err)
	}
	if got := g.git(g.remote, "log", "--format=%s", "-1", "windkraft/7"); strings.TrimSpace(got) != "feat: work of the fake agent" {
		t.Fatalf("branch not pushed, remote has %q", got)
	}
	if fin.Pushed == nil || !*fin.Pushed {
		t.Fatalf("the finished frame does not say the branch was pushed: %v", fin.Pushed)
	}
}

func TestRunPushesTheBranchOfTheFrameUnderItsName(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.Branch = "feat/some-change" })
	if fin.Error != nil || fin.Pushed == nil || !*fin.Pushed {
		t.Fatalf("got %+v", fin)
	}
	if got := g.git(g.remote, "log", "--format=%s", "-1", "feat/some-change"); strings.TrimSpace(got) != "feat: work of the fake agent" {
		t.Fatalf("remote has %q", got)
	}
	if got := remoteBranches(g); strings.TrimSpace(got) != "" {
		t.Fatalf("a branch of the number reached the remote: %q", got)
	}
	if start.Branch != "feat/some-change" {
		t.Fatalf("start %+v", start)
	}
}

func TestRunWithoutACommitPushesNothingAndSaysSo(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	_, fin := runOne(t, g, "mode=ok_no_commit\n")
	if fin.Error != nil || fin.Result == nil {
		t.Fatalf("got %+v", fin)
	}
	if fin.Pushed == nil || *fin.Pushed {
		t.Fatalf("the finished frame says the empty branch was pushed: %v", fin.Pushed)
	}
	if got := remoteBranches(g); strings.TrimSpace(got) != "" {
		t.Fatalf("an empty branch reached the remote: %q", got)
	}
}

func TestACleanupFrameDeletesTheBranchOfTheFrame(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, _ := runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.Branch = "fix/cleanup-me" })
	g.srv.send(wire.Cleanup{Type: wire.TypeCleanup, TaskID: start.TaskID, TaskNumber: start.TaskNumber, Branch: start.Branch})
	g.srv.waitFor("cleanup_finished", func() bool { return slices.Contains(g.srv.cleanupFinished, start.TaskID) })
	repo := filepath.Join(g.ws.Root(), "mirrors", "example__shop")
	if out := g.git(repo, "branch", "--list", "fix/cleanup-me"); strings.TrimSpace(out) != "" {
		t.Fatalf("the branch stays: %q", out)
	}
}

func TestFinishedSaysWhetherTheBranchMoved(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		brief string
		want  bool
	}{
		{"an agent that commits", "mode=ok\n", true},
		{"an agent that makes no commit", "mode=ok_no_commit\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newRig(t)
			_, fin := runOne(t, g, tt.brief)
			if fin.BranchMoved == nil || *fin.BranchMoved != tt.want {
				t.Fatalf("branch_moved = %v, want %v", fin.BranchMoved, tt.want)
			}
			if fin.MovedTipPushed == nil || *fin.MovedTipPushed != tt.want {
				t.Fatalf("moved_tip_pushed = %v, want %v", fin.MovedTipPushed, tt.want)
			}
		})
	}
}

func TestFinishedCountsUnpushedCommitsOfAnEarlierRunAsMoved(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	first, fin := runOne(t, g, "mode=ok_no_commit\n")
	if fin.BranchMoved == nil || *fin.BranchMoved {
		t.Fatalf("first run: branch_moved = %v, want false", fin.BranchMoved)
	}
	worktree, err := g.ws.WorktreeDir(first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	g.git(worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work that was never pushed")
	second := newStart("mode=ok_no_commit\n", func(s *wire.Start) { s.TaskID = first.TaskID })
	g.srv.send(second)
	fin = g.srv.waitFinished(second.RunID, 1)
	if fin.BranchMoved == nil || !*fin.BranchMoved {
		t.Fatalf("second run: branch_moved = %v, want true", fin.BranchMoved)
	}
}

// The branch is on the remote from the first run, the commit of the second is not.
func TestFinishedDoesNotCountATipTheRemoteRefused(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	first, _ := runOne(t, g, "mode=ok\n")
	worktree, err := g.ws.WorktreeDir(first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	g.git(worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work the remote refuses")
	hook := filepath.Join(g.remote, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil { //nolint:gosec // a hook has to run
		t.Fatal(err)
	}
	second := newStart("mode=ok_no_commit\n", func(s *wire.Start) { s.TaskID = first.TaskID })
	g.srv.send(second)
	fin := g.srv.waitFinished(second.RunID, 1)
	if fin.Error == nil || !strings.Contains(*fin.Error, "push the branch") {
		t.Fatalf("error = %v, want a failed push", fin.Error)
	}
	if fin.BranchMoved == nil || !*fin.BranchMoved || fin.MovedTipPushed == nil || *fin.MovedTipPushed {
		t.Fatalf("branch_moved = %v, moved_tip_pushed = %v, want true and false", fin.BranchMoved, fin.MovedTipPushed)
	}
}

func TestFinishedCarriesTheDiffIdentity(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	_, fin := runOne(t, g, "mode=ok\n")
	if fin.DiffIdentity == nil || !strings.HasPrefix(*fin.DiffIdentity, "v1:") {
		t.Fatalf("diff_identity = %v", fin.DiffIdentity)
	}
	if fin.ChangeIdentity == nil || !strings.HasPrefix(*fin.ChangeIdentity, "v1:") {
		t.Fatalf("change_identity = %v", fin.ChangeIdentity)
	}
}

func TestFinishedLeavesOutADiffIdentityItCannotCompute(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	// A worktree off its branch cannot say what the push sends.
	first, _ := runOne(t, g, "mode=ok\n")
	worktree, err := g.ws.WorktreeDir(first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	g.git(worktree, "checkout", "--quiet", "--detach", "HEAD~1")
	second := newStart("mode=ok_no_commit\n", func(s *wire.Start) { s.TaskID = first.TaskID })
	g.srv.send(second)
	fin := g.srv.waitFinished(second.RunID, 1)
	if fin.Result == nil || fin.DiffIdentity != nil || fin.ChangeIdentity != nil {
		t.Fatalf("result %v, diff_identity %v, want a result without identity", fin.Result, fin.DiffIdentity)
	}
}

func TestStartWithReadonlyRepositoriesSkipsThoseThePolicyDoesNotAllow(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) {
		o.Policy = wire.Policy{Repositories: []string{"example/shop", "example/billing"}}
	})
	testutil.AddGitRemoteEnv(t, g.env, "example", "billing")
	testutil.AddGitRemoteEnv(t, g.env, "example", "secret")
	start, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) {
		s.ReadonlyRepositories = []wire.ReadonlyRepository{
			{RepositoryURL: "https://github.com/example/billing", DefaultBranch: "main"},
			{RepositoryURL: "https://github.com/example/secret", DefaultBranch: "main"},
		}
	})
	if fin.Error != nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("the run did not end normally: %+v", fin)
	}
	out := g.srv.output(start.RunID)
	dir := filepath.Join(g.ws.Root(), "tasks", start.TaskID.String(), "readonly")
	for _, want := range []string{"readonly-entries=example__billing\r\n", "--add-dir " + dir} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "example__secret") {
		t.Errorf("a repository outside the policy was checked out:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "example__secret")); !os.IsNotExist(err) {
		t.Error("the checkout of the repository outside the policy exists")
	}
}

func TestStartWithoutReadonlyRepositoriesHasNoReadonlyDir(t *testing.T) {
	t.Setenv("WINDKRAFT_READONLY_DIR", "/inherited")
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error != nil {
		t.Fatal(*fin.Error)
	}
	out := g.srv.output(start.RunID)
	if !strings.Contains(out, "readonly-dir=none") || strings.Contains(out, "--add-dir") {
		t.Errorf("the agent sees a read-only directory:\n%s", out)
	}
}

func mustRunDir(t *testing.T, g *rig, s wire.Start) string {
	t.Helper()
	dir, err := g.ws.RunDir(s.TaskID, s.RunID)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRunFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		brief     string
		opts      []startOption
		check     func(*testing.T, wire.Finished)
		wantPush  bool
		outputHas string
	}{
		{
			name: "non-zero exit", brief: "mode=exit1\n", outputHas: "something broke",
			check: func(t *testing.T, f wire.Finished) {
				if f.ExitCode == nil || *f.ExitCode != 1 || f.Result != nil || f.Error != nil {
					t.Fatalf("got %+v", f)
				}
			},
		},
		{
			name: "no result", brief: "mode=noresult\n",
			check: func(t *testing.T, f wire.Finished) {
				if f.ExitCode == nil || *f.ExitCode != 0 || f.Result != nil {
					t.Fatalf("got %+v", f)
				}
			},
		},
		{
			name: "invalid result is sent raw and not pushed", brief: "mode=invalid\n",
			check: func(t *testing.T, f wire.Finished) {
				if f.Result == nil || *f.Result != "this is not json" {
					t.Fatalf("got %+v", f)
				}
			},
		},
		{
			name: "result above 1 MiB", brief: "mode=bigresult\n",
			check: func(t *testing.T, f wire.Finished) {
				if f.Result != nil || f.Error == nil || !strings.Contains(*f.Error, "1 MiB") {
					t.Fatalf("got %+v", f)
				}
			},
		},
		{
			name: "result is a symlink", brief: "mode=symlink_result\n",
			check: func(t *testing.T, f wire.Finished) {
				if f.Result != nil || f.Error == nil || !strings.Contains(*f.Error, "not a regular file") {
					t.Fatalf("got %+v", f)
				}
			},
		},
		{
			name: "result is a pipe", brief: "mode=fifo_result\n",
			check: func(t *testing.T, f wire.Finished) {
				if f.Result != nil || f.Error == nil || !strings.Contains(*f.Error, "not a regular file") {
					t.Fatalf("got %+v", f)
				}
			},
		},
		{
			name: "result is not UTF-8", brief: "mode=bad_utf8\n",
			check: func(t *testing.T, f wire.Finished) {
				if f.Result != nil || f.Error == nil || !strings.Contains(*f.Error, "UTF-8") {
					t.Fatalf("got %+v", f)
				}
			},
		},
		{
			name: "timeout", brief: "mode=hang\n", opts: []startOption{func(s *wire.Start) { s.TimeoutSecs = 1 }},
			check: func(t *testing.T, f wire.Finished) {
				if !f.TimedOut || f.Stopped || f.ExitCode == nil || *f.ExitCode != 143 || f.Result != nil {
					t.Fatalf("got %+v exit=%v", f, f.ExitCode)
				}
			},
		},
		{
			name: "timeout of an agent that ignores SIGTERM ends with SIGKILL", brief: "mode=stubborn\n",
			opts: []startOption{func(s *wire.Start) { s.TimeoutSecs = 1 }},
			check: func(t *testing.T, f wire.Finished) {
				if !f.TimedOut || f.ExitCode == nil || *f.ExitCode != 137 {
					t.Fatalf("got %+v exit=%v", f, f.ExitCode)
				}
			},
		},
		{
			name: "result file written and agent idle: ended after the settle time", brief: "mode=result_hang\n", wantPush: true,
			check: func(t *testing.T, f wire.Finished) {
				if f.TimedOut || f.Stopped || f.Result == nil || !strings.Contains(*f.Result, "written, then idle") || f.ExitCode == nil || *f.ExitCode != 143 {
					t.Fatalf("got %+v exit=%v", f, f.ExitCode)
				}
			},
		},
		{
			name: "usage limit text in the output of a run that timed out is not a limit", brief: "mode=usage_chatty\n",
			opts: []startOption{func(s *wire.Start) { s.TimeoutSecs = 1 }},
			check: func(t *testing.T, f wire.Finished) {
				if f.UsageLimit || !f.TimedOut {
					t.Fatalf("got %+v", f)
				}
			},
		},
		{
			name: "usage limit", brief: "mode=usage\n", outputHas: "usage limit reached",
			check: func(t *testing.T, f wire.Finished) {
				if !f.UsageLimit || f.UsageLimitUtil == nil || f.UsageLimitUtil.UTC().Hour() != 15 || f.Result != nil || f.TimedOut || f.Stopped {
					t.Fatalf("got %+v until=%v", f, f.UsageLimitUtil)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newRig(t)
			start, fin := runOne(t, g, tt.brief, tt.opts...)
			tt.check(t, fin)
			if tt.outputHas != "" && !strings.Contains(g.srv.output(start.RunID), tt.outputHas) {
				t.Errorf("output lacks %q", tt.outputHas)
			}
			if pushed := remoteBranches(g) != ""; pushed != tt.wantPush {
				t.Errorf("branch pushed = %v, want %v", pushed, tt.wantPush)
			}
		})
	}
}

func TestStop(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.start()
	start := newStart("mode=hang\n")
	g.srv.send(start)
	g.srv.waitFor("started and output", func() bool {
		return g.srv.started[start.RunID] == 1 && strings.Contains(string(g.srv.received[start.RunID]), "cwd=")
	})
	g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: start.RunID})
	fin := g.srv.waitFinished(start.RunID, 1)
	if !fin.Stopped || fin.TimedOut || fin.Result != nil {
		t.Fatalf("got %+v", fin)
	}
	if fin.ExitCode == nil || *fin.ExitCode != 143 {
		t.Fatalf("exit code %v", fin.ExitCode)
	}
}

func TestStopOfUnknownRunIsIgnored(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.start()
	g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: uuid.New()})
	// The connection stays usable.
	start := newStart("mode=noresult\n")
	g.srv.send(start)
	g.srv.waitFinished(start.RunID, 1)
}

func TestStartWithKnownRunIDIsIgnored(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, _ := runOne(t, g, "mode=noresult\n")
	g.srv.send(start)
	g.srv.ack(start.RunID)
	g.srv.waitFor("the run directory to hold the ack", func() bool {
		_, err := os.Stat(filepath.Join(mustRunDir(t, g, start), "acked"))
		return err == nil
	})
	g.srv.send(start) // known after the ack too
	// A marker run proves the runner handled both duplicates.
	marker := newStart("mode=noresult\n")
	g.srv.send(marker)
	g.srv.waitFinished(marker.RunID, 1)
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if g.srv.started[start.RunID] != 1 || len(g.srv.finished[start.RunID]) != 1 {
		t.Fatalf("the run ran again: started %d, finished %d", g.srv.started[start.RunID], len(g.srv.finished[start.RunID]))
	}
}

func TestAgentThatCannotResumeStartsFresh(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) {
		o.Adapters = []agent.Adapter{fakeAdapter{bin: testutil.BuildTool(t, "fakeagent"), fresh: true}}
	})
	first, fin := runOne(t, g, "mode=noresult\n")
	if fin.Error != nil {
		t.Fatal(*fin.Error)
	}
	if _, ok := g.ws.StoredAgentSession(first.TaskID, first.SessionID); ok {
		t.Fatal("the runner stored a session of an agent that cannot resume")
	}
	second := newStart("mode=noresult\n", func(s *wire.Start) {
		s.TaskID, s.SessionID, s.Resume = first.TaskID, first.SessionID, true
	})
	g.srv.send(second)
	if fin := g.srv.waitFinished(second.RunID, 1); fin.Error != nil {
		t.Fatal(*fin.Error)
	}
	if out := g.srv.output(second.RunID); !strings.Contains(out, "--resume=false") {
		t.Fatalf("the second run did not start fresh:\n%s", out)
	}
	if _, ok := g.ws.StoredAgentSession(first.TaskID, first.SessionID); ok {
		t.Fatal("the runner stored a session after the second run")
	}
}

func TestResumeUsesStoredAgentSession(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	first, fin := runOne(t, g, "mode=noresult\n")
	if fin.Error != nil {
		t.Fatal(*fin.Error)
	}
	second := newStart("mode=noresult\n", func(s *wire.Start) {
		s.TaskID, s.SessionID, s.Resume = first.TaskID, first.SessionID, true
	})
	g.srv.send(second)
	if fin := g.srv.waitFinished(second.RunID, 1); fin.Error != nil {
		t.Fatal(*fin.Error)
	}

	sessionOf := func(out string) string {
		for _, line := range strings.Split(out, "\n") {
			if _, rest, ok := strings.Cut(line, "--session "); ok {
				return strings.Fields(rest)[0]
			}
		}
		return ""
	}
	out1, out2 := g.srv.output(first.RunID), g.srv.output(second.RunID)
	if sessionOf(out1) == "" || sessionOf(out1) != sessionOf(out2) {
		t.Fatalf("agent session differs:\n%s\n%s", out1, out2)
	}
	if !strings.Contains(out1, "--resume=false") || !strings.Contains(out2, "--resume=true") {
		t.Fatalf("resume flags wrong:\n%s\n%s", out1, out2)
	}
	if sessionOf(out1) == first.SessionID.String() {
		t.Error("the agent session ID is the windkraft session ID: the mapping is not used")
	}
	// The worktree is shared: the second run does not create a new one.
	if _, err := os.Stat(filepath.Join(mustRunDir(t, g, first), "brief.md")); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidStartFramesAreAnsweredAndTouchNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*wire.Start)
	}{
		{"step key with traversal", func(s *wire.Start) { s.StepKey = "../../etc" }},
		{"default branch as option", func(s *wire.Start) { s.DefaultBranch = "--upload-pack=touch /tmp/pwned" }},
		{"foreign repository host", func(s *wire.Start) { s.RepositoryURL = "https://evil.example/a/b" }},
		{"file repository", func(s *wire.Start) { s.RepositoryURL = "file:///etc" }},
		{"repository of dots", func(s *wire.Start) { s.RepositoryURL = "https://github.com/example/.." }},
		{"negative task number", func(s *wire.Start) { s.TaskNumber = -1 }},
		{"model as option", func(s *wire.Start) { s.Model = "--dangerously-skip-permissions" }},
		{"unknown agent type", func(s *wire.Start) { s.AgentType = "other" }},
		{"zero timeout", func(s *wire.Start) { s.TimeoutSecs = 0 }},
		{"negative lease", func(s *wire.Start) { s.Lease = -1 }},
		{"push rule with a line break", func(s *wire.Start) { s.PushRule.BlockedPaths = []string{"a\nb"} }},
		{"model with a space", func(s *wire.Start) { s.Model = "opus --settings /tmp/evil.json" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newRig(t)
			start, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) { tt.mutate(s) })
			if fin.Error == nil || fin.ExitCode != nil || fin.Result != nil {
				t.Fatalf("got %+v", fin)
			}
			if _, err := os.Stat("/tmp/pwned"); err == nil {
				t.Fatal("a command line injection ran")
			}
			if entries, _ := os.ReadDir(filepath.Join(g.ws.Root(), "mirrors")); len(entries) != 0 {
				t.Fatalf("a repository was cloned for an invalid frame: %v", entries)
			}
			if dir, _ := g.ws.WorktreeDir(start.TaskID); dirExists(dir) {
				t.Fatal("a worktree exists for an invalid frame")
			}
		})
	}
}

func dirExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestReconnectInTheMiddleOfOutputResumesFromOffset(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	gate := filepath.Join(t.TempDir(), "gate")
	start := newStart("mode=big\ngate=" + gate + "\n")

	var dropped bool
	g.srv.onOutput = func(c *conn, _ uuid.UUID, total int) {
		g.srv.mu.Lock()
		first := !dropped && total >= 100_000
		if first {
			dropped = true
		}
		g.srv.mu.Unlock()
		if first {
			_ = c.ws.CloseNow()
		}
	}
	g.start()
	g.srv.send(start)
	g.srv.waitConns(2)
	g.srv.mu.Lock()
	secondHello := g.srv.conns[1].hello
	atDrop := len(g.srv.received[start.RunID])
	g.srv.mu.Unlock()
	if !slices.ContainsFunc(secondHello.Runs, func(r wire.RunReport) bool { return r.RunID == start.RunID && r.State == "running" }) {
		t.Fatalf("second hello does not list the running run: %+v", secondHello.Runs)
	}
	if atDrop < 100_000 {
		t.Fatalf("dropped too early: %d", atDrop)
	}

	// Output is complete up to the gate. Open it after the reconnect.
	g.srv.waitFor("all output before the gate", func() bool {
		return strings.Contains(string(g.srv.received[start.RunID]), "line 004999")
	})
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fin := g.srv.waitFinished(start.RunID, 1)
	if fin.ExitCode == nil || *fin.ExitCode != 0 || fin.Result == nil {
		t.Fatalf("got %+v", fin)
	}
	spool, err := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "output.spool"))
	if err != nil {
		t.Fatal(err)
	}
	if got := g.srv.output(start.RunID); got != string(spool) || int64(len(spool)) != fin.OutputSize {
		t.Fatalf("server got %d bytes, spool has %d, finished says %d", len(got), len(spool), fin.OutputSize)
	}
	for i := range 5000 {
		if !strings.Contains(string(spool), "line "+pad6(i)+" ") {
			t.Fatalf("line %d is missing", i)
		}
	}
}

func pad6(n int) string {
	s := "000000" + itoa(n)
	return s[len(s)-6:]
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestFinishedIsResentUntilAcknowledged(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, _ := runOne(t, g, "mode=ok\n")

	for i := 2; i <= 3; i++ {
		g.srv.dropCurrent()
		fin := g.srv.waitFinished(start.RunID, i)
		if fin.Result == nil || fin.RunID != start.RunID {
			t.Fatalf("resent frame %d is %+v", i, fin)
		}
		g.srv.mu.Lock()
		h := g.srv.conns[len(g.srv.conns)-1].hello
		g.srv.mu.Unlock()
		if !slices.ContainsFunc(h.Runs, func(r wire.RunReport) bool { return r.RunID == start.RunID && r.State == "finished" }) {
			t.Fatalf("hello %d lacks the finished run: %+v", i, h.Runs)
		}
	}
	g.srv.ack(start.RunID)
	// After the ack the run no longer shows in a hello.
	n := g.srv.connCount()
	g.srv.waitFor("the ack to be stored", func() bool {
		_, err := os.Stat(filepath.Join(mustRunDir(t, g, start), "acked"))
		return err == nil
	})
	g.srv.dropCurrent()
	g.srv.waitConns(n + 1)
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if h := g.srv.conns[len(g.srv.conns)-1].hello; len(h.Runs) != 0 {
		t.Fatalf("an acknowledged run is still reported: %+v", h.Runs)
	}
	if len(g.srv.finished[start.RunID]) != 3 {
		t.Fatalf("finished sent %d times", len(g.srv.finished[start.RunID]))
	}
}

func TestServerAsksForOutputAgainWith4004(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, _ := runOne(t, g, "mode=noresult\n")
	n := g.srv.connCount()
	if c := g.srv.current(); c != nil {
		_ = c.ws.Close(4004, "short output")
	}
	g.srv.waitConns(n + 1)
	g.srv.waitFinished(start.RunID, 2)
}

func TestCloseCodesEndTheRunner(t *testing.T) {
	t.Parallel()
	tests := []struct {
		code int
		want error
	}{
		{wire.CloseProtocol, runner.ErrProtocol},
		{wire.CloseReplaced, runner.ErrReplaced},
	}
	for _, tt := range tests {
		t.Run(tt.want.Error(), func(t *testing.T) {
			g := newRig(t)
			g.srv.closeCode = tt.code
			g.start()
			select {
			case err := <-g.done:
				g.done <- err
				if !errors.Is(err, tt.want) {
					t.Fatalf("error %v, want %v", err, tt.want)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("the runner did not stop")
			}
			if g.srv.connCount() != 1 {
				t.Fatalf("the runner reconnected %d times", g.srv.connCount())
			}
		})
	}
}

func TestADisabledRunnerStaysAndAsksAgain(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) { o.DisabledRetry = 20 * time.Millisecond })
	g.srv.closeCode = wire.CloseDisabled
	g.start()
	g.srv.waitConns(3)
	select {
	case err := <-g.done:
		g.done <- err
		t.Fatalf("the runner stopped: %v", err)
	default:
	}
	// Enabled again: the runner works without a restart.
	g.srv.mu.Lock()
	g.srv.closeCode = 0
	g.srv.mu.Unlock()
	g.srv.waitFor("a heartbeat on a working connection", func() bool { return g.srv.heartbeats > 0 })
}

func TestReconnectsForever(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.srv.closeCode = 1011
	g.start()
	g.srv.waitConns(4)
	g.srv.mu.Lock()
	g.srv.closeCode = 0
	g.srv.mu.Unlock()
	g.srv.waitFor("a heartbeat on a working connection", func() bool { return g.srv.heartbeats > 0 })
}

// It takes one heartbeat and the 10 seconds a ping may stay without an answer.
func TestLeavesASilentServer(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.srv.silent = true
	g.start()
	g.srv.waitConns(2)
}

func TestWrongTokenIsRetried(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) { o.Token = "wrong" })
	g.start()
	g.srv.waitFor("three attempts", func() bool { return g.srv.badToken >= 3 })
	select {
	case err := <-g.done:
		t.Fatalf("the runner stopped: %v", err)
	default:
	}
}

func TestCleanup(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, _ := runOne(t, g, "mode=ok\n")
	g.srv.ack(start.RunID)
	worktree, _ := g.ws.WorktreeDir(start.TaskID)
	if !dirExists(worktree) {
		t.Fatal("no worktree before the cleanup")
	}
	g.srv.send(wire.Cleanup{Type: wire.TypeCleanup, TaskID: start.TaskID, TaskNumber: start.TaskNumber, Branch: start.Branch})
	g.srv.waitFor("cleanup_finished", func() bool { return slices.Contains(g.srv.cleanupFinished, start.TaskID) })
	taskDir, _ := g.ws.TaskDir(start.TaskID)
	if dirExists(taskDir) {
		t.Fatal("the task directory is still there")
	}
	if slices.Contains(g.ws.Tasks(), start.TaskID) {
		t.Fatal("the task is still listed")
	}
	// A cleanup of a task without a workspace is answered too.
	other := uuid.New()
	g.srv.send(wire.Cleanup{Type: wire.TypeCleanup, TaskID: other, TaskNumber: 99, Branch: "windkraft/99"})
	g.srv.waitFor("second cleanup_finished", func() bool { return slices.Contains(g.srv.cleanupFinished, other) })
}

func TestACheckedCleanupRemovesOnlyAWorkspaceWithoutUnpushedWork(t *testing.T) {
	t.Parallel()
	for name, unpushed := range map[string]bool{"all pushed": false, "with an untracked file": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newRig(t)
			start, _ := runOne(t, g, "mode=ok\n")
			g.srv.ack(start.RunID)
			worktree, _ := g.ws.WorktreeDir(start.TaskID)
			if unpushed {
				if err := os.WriteFile(filepath.Join(worktree, "notes.txt"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			g.srv.send(wire.Cleanup{Type: wire.TypeCleanup, TaskID: start.TaskID, TaskNumber: start.TaskNumber, Branch: start.Branch, KeepUnpushed: true})
			g.srv.waitFor("cleanup_finished", func() bool { return slices.Contains(g.srv.cleanupFinished, start.TaskID) })
			if kept := slices.Contains(g.srv.cleanupKept, start.TaskID); kept != unpushed {
				t.Errorf("kept = %v, want %v", kept, unpushed)
			}
			if exists := dirExists(worktree); exists != unpushed {
				t.Errorf("the worktree exists = %v, want %v", exists, unpushed)
			}
		})
	}
}

// A release up to 0.8 kept checkouts of a skills repository in the work
// directory, with read-only files. A cleanup removes them.
func TestCleanupRemovesTheOldSkillsDirectory(t *testing.T) {
	g := newRig(t)
	start, _ := runOne(t, g, "mode=ok\n")
	old := filepath.Join(g.ws.Root(), "skills", "abc", "def")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "SKILL.md"), []byte("old"), 0o400); err != nil {
		t.Fatal(err)
	}
	g.srv.send(wire.Cleanup{Type: wire.TypeCleanup, TaskID: start.TaskID, TaskNumber: start.TaskNumber, Branch: start.Branch})
	g.srv.waitFor("cleanup_finished", func() bool { return slices.Contains(g.srv.cleanupFinished, start.TaskID) })
	if _, err := os.Stat(filepath.Join(g.ws.Root(), "skills")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the old skills directory is still there: %v", err)
	}
}

func TestCleanupStopsARunningRun(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.start()
	start := newStart("mode=hang\n")
	g.srv.send(start)
	g.srv.waitFor("output", func() bool { return strings.Contains(string(g.srv.received[start.RunID]), "cwd=") })
	g.srv.send(wire.Cleanup{Type: wire.TypeCleanup, TaskID: start.TaskID, TaskNumber: start.TaskNumber, Branch: start.Branch})
	g.srv.waitFor("cleanup_finished", func() bool { return slices.Contains(g.srv.cleanupFinished, start.TaskID) })
}

func TestShutdownEndsRunsAndReportsThem(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.start()
	start := newStart("mode=hang\n")
	g.srv.send(start)
	g.srv.waitFor("output", func() bool { return strings.Contains(string(g.srv.received[start.RunID]), "cwd=") })
	if err := g.stop(); err != nil {
		t.Fatalf("shutdown returned %v", err)
	}
	// The frame may still be in flight to the fake server when the runner has closed.
	g.srv.waitFinished(start.RunID, 1)
	g.srv.mu.Lock()
	fins := g.srv.finished[start.RunID]
	g.srv.mu.Unlock()
	if fins[0].Error == nil || !strings.Contains(*fins[0].Error, "shut down") || fins[0].Stopped {
		t.Fatalf("got %+v", fins[0])
	}
}

func TestNoNewWorkAfterShutdownStarts(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.start()
	g.srv.waitConns(1)
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
}

func TestRunsEndedWithTheProcessAreReportedAfterARestart(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	taskID, runID := uuid.New(), uuid.New()
	dir, err := g.ws.RunDir(taskID, runID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "output.spool"), []byte("half of the output"), 0o600); err != nil {
		t.Fatal(err)
	}
	g.start()
	fin := g.srv.waitFinished(runID, 1)
	if !fin.Interrupted || fin.Error == nil || !strings.Contains(*fin.Error, "restarted") || fin.ExitCode != nil || fin.OutputSize != 18 {
		t.Fatalf("got %+v", fin)
	}
	if got := g.srv.output(runID); got != "half of the output" {
		t.Fatalf("output %q", got)
	}
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
	// A finished frame that was kept on disk is resent as it was.
	runID2 := uuid.New()
	dir2, _ := g.ws.RunDir(taskID, runID2)
	if err := os.MkdirAll(dir2, 0o700); err != nil {
		t.Fatal(err)
	}
	kept, _ := json.Marshal(wire.Finished{Type: wire.TypeFinished, RunID: runID2, OutputSize: 0, UsageLimit: true})
	if err := os.WriteFile(filepath.Join(dir2, "finished.json"), kept, 0o600); err != nil {
		t.Fatal(err)
	}
	g2 := newRig(t, func(o *runner.Options) { o.Workspace = g.ws })
	g2.start()
	if f := g2.srv.waitFinished(runID2, 1); !f.UsageLimit {
		t.Fatalf("kept frame changed: %+v", f)
	}
}

func TestOutputAboveTheLimitEndsTheRun(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) { o.SpoolLimit = 64 << 10 })
	gate := filepath.Join(t.TempDir(), "never")
	start, fin := runOne(t, g, "mode=big\ngate="+gate+"\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "larger than the limit") || fin.Result != nil {
		t.Fatalf("got %+v", fin)
	}
	if fin.OutputSize > 64<<10 || int64(len(g.srv.output(start.RunID))) != fin.OutputSize {
		t.Fatalf("output size %d, received %d", fin.OutputSize, len(g.srv.output(start.RunID)))
	}
}

func TestResumeFallsBackToAFreshSession(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	first, _ := runOne(t, g, "mode=noresult\n")
	second := newStart("mode=resume_fail\n", func(s *wire.Start) {
		s.TaskID, s.SessionID, s.Resume = first.TaskID, first.SessionID, true
	})
	g.srv.send(second)
	fin := g.srv.waitFinished(second.RunID, 1)
	if fin.Result == nil || !strings.Contains(*fin.Result, "fresh session") {
		t.Fatalf("got %+v", fin)
	}
	out := g.srv.output(second.RunID)
	if !strings.Contains(out, "--resume=true") || !strings.Contains(out, "--resume=false") || !strings.Contains(out, "No conversation found") {
		t.Fatalf("both attempts expected in the output:\n%s", out)
	}
	g.srv.waitFor("one started frame", func() bool { return g.srv.started[second.RunID] == 1 })
}

func TestRestartWithAValidResultReportsItAndPushesTheBranch(t *testing.T) {
	t.Run("new", func(t *testing.T) { restartWithResult(t, false, false) })
	t.Run("owned", func(t *testing.T) { restartWithResult(t, true, false) })
	t.Run("direct push", func(t *testing.T) { restartWithResult(t, false, true) })
}

func restartWithResult(t *testing.T, owned, direct bool) {
	t.Helper()
	t.Parallel()
	g := newRig(t)
	taskID, runID := uuid.New(), uuid.New()
	if owned {
		g.git(g.remote, "branch", "windkraft/11", "main")
	}
	prep, err := g.ws.Prepare(context.Background(), workspace.PrepareInput{
		TaskID: taskID, RunID: runID, TaskNumber: 11, Branch: "windkraft/11", BranchPushed: owned, RepositoryURL: "https://github.com/example/shop", DefaultBranch: "main", Brief: "x",
	})
	if err != nil {
		t.Fatal(err)
	}
	if direct {
		g.git(prep.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: direct push")
		g.git(prep.Worktree, "push", "origin", "HEAD")
	}
	g.git(prep.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: before the restart")
	if err := os.WriteFile(prep.ResultFile, []byte(`{"outcome":"done","comment":"c"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	meta := `{"lease":3,"push":true,"push_rule":{"require_signoff":false,"require_signature":false,"blocked_paths":[]},"default_branch":"main"}`
	if err := os.WriteFile(filepath.Join(prep.RunDir, "run.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	g.start()
	fin := g.srv.waitFinished(runID, 1)
	if fin.Result == nil || fin.Error != nil {
		t.Fatalf("got %+v", fin)
	}
	if fin.Lease != 3 || fin.Pushed == nil || !*fin.Pushed {
		t.Errorf("lease = %d, pushed = %v", fin.Lease, fin.Pushed)
	}
	if got := g.git(g.remote, "log", "--format=%s", "-1", "windkraft/11"); strings.TrimSpace(got) != "feat: before the restart" {
		t.Fatalf("branch not pushed: %q", got)
	}
	if tip := strings.TrimSpace(g.git(g.remote, "rev-parse", "windkraft/11")); fin.PushedCommit == nil || *fin.PushedCommit != tip {
		t.Errorf("pushed_commit = %v, want %s", fin.PushedCommit, tip)
	}
	// The runner asked the server before it pushed.
	if got := g.srv.confirmsOf(taskID); len(got) != 1 || got[0].Lease != 3 || got[0].Effect != wire.EffectPush {
		t.Errorf("confirm frames = %+v", got)
	}
}

// The runner can die while it prepares a run. The lease must be on disk by then.
func TestTheLeaseIsOnDiskBeforeTheRunIsPrepared(t *testing.T) {
	t.Parallel()
	found := make(chan string, 1)
	g := newRig(t, func(o *runner.Options) {
		o.HostPreflight = func(_ context.Context, _ agent.Adapter, dir string) host.Result {
			data, err := os.ReadFile(filepath.Join(dir, "run.json")) //nolint:gosec // a file of the test
			if err != nil {
				data = []byte(err.Error())
			}
			select {
			case found <- string(data):
			default:
			}
			return host.Result{}
		}
	})
	runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.Lease = 7 })
	if got := <-found; !strings.Contains(got, `"lease":7`) {
		t.Errorf("run.json during the preparation: %s", got)
	}
}

func TestRestartOfARunWithoutRunDataStillAsksBeforeItPushes(t *testing.T) {
	g := newRig(t)
	taskID, runID := uuid.New(), uuid.New()
	prep, err := g.ws.Prepare(context.Background(), workspace.PrepareInput{
		TaskID: taskID, RunID: runID, TaskNumber: 12, Branch: "windkraft/12", RepositoryURL: "https://github.com/example/shop", DefaultBranch: "main", Brief: "x",
	})
	if err != nil {
		t.Fatal(err)
	}
	g.git(prep.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: before the restart")
	if err := os.WriteFile(prep.ResultFile, []byte(`{"outcome":"done","comment":"c"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// A run an older runner started left no run.json. It is pushed only when the server says yes.
	g.srv.mu.Lock()
	g.srv.confirmAnswer = func(wire.Confirm) bool { return false }
	g.srv.mu.Unlock()
	g.start()
	fin := g.srv.waitFinished(runID, 1)
	if fin.Error == nil || !strings.Contains(*fin.Error, "did not confirm") {
		t.Fatalf("got %+v", fin)
	}
	if got := remoteBranches(g); strings.Contains(got, "windkraft/12") {
		t.Fatalf("the branch was pushed: %q", got)
	}
	if got := g.srv.confirmsOf(taskID); len(got) != 1 || got[0].Lease != 0 {
		t.Errorf("confirm frames = %+v", got)
	}
}

// The process of the runner ends after the agent did and before the frame of the
// run is kept: the next process recovers the run.
func TestARecoveredRunSaysWhetherTheRemoteHoldsTheMovedTip(t *testing.T) {
	t.Parallel()
	commit := func(g *rig, worktree string) {
		g.git(worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work of the run")
	}
	remove := func(t *testing.T, path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	yes, no := true, false
	tests := []struct {
		name            string
		brief           string
		setup           func(t *testing.T, g *rig, dir, worktree string)
		want            *bool
		wantMoved       *bool
		wantInterrupted bool
		wantError       string
	}{
		{
			name: "a pushed fix without a result", brief: "mode=ok\n",
			setup: func(t *testing.T, _ *rig, dir, _ string) {
				remove(t, filepath.Join(dir, workspace.OutDir, workspace.ResultFile))
			},
			want: &yes, wantMoved: &yes, wantInterrupted: true, wantError: "the runner restarted",
		},
		{
			name: "a valid result whose commit the runner pushes", brief: "mode=ok_no_commit\n",
			setup: func(_ *testing.T, g *rig, _, worktree string) { commit(g, worktree) },
			want:  &yes, wantMoved: &yes,
		},
		{
			name: "an unpushed commit of an earlier run", brief: "mode=ok_no_commit\n",
			setup: func(t *testing.T, g *rig, dir, worktree string) {
				commit(g, worktree)
				head := strings.TrimSpace(g.git(worktree, "rev-parse", "HEAD"))
				if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(`{"start_head":"`+head+`"}`), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: &yes, wantMoved: &yes,
		},
		{
			name: "no new commit", brief: "mode=ok_no_commit\n",
			setup: func(*testing.T, *rig, string, string) {},
			want:  &no, wantMoved: &no,
		},
		{
			name: "a push the remote refuses", brief: "mode=ok\n",
			setup: func(t *testing.T, g *rig, _, worktree string) {
				commit(g, worktree)
				hook := filepath.Join(g.remote, "hooks", "pre-receive")
				if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil { //nolint:gosec // a hook has to run
					t.Fatal(err)
				}
			},
			want: &no, wantMoved: &yes, wantError: "push the branch",
		},
		{
			name: "no start tip", brief: "mode=ok\n",
			setup: func(t *testing.T, _ *rig, dir, _ string) { remove(t, filepath.Join(dir, "run.json")) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newRig(t)
			start, _ := runOne(t, g, tt.brief)
			if err := g.stop(); err != nil {
				t.Fatal(err)
			}
			dir, err := g.ws.RunDir(start.TaskID, start.RunID)
			if err != nil {
				t.Fatal(err)
			}
			worktree, err := g.ws.WorktreeDir(start.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			remove(t, filepath.Join(dir, "finished.json"))
			if err := os.Remove(filepath.Join(dir, "acked")); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			tt.setup(t, g, dir, worktree)

			next := newRig(t, func(o *runner.Options) { o.Workspace = g.ws })
			next.start()
			fin := next.srv.waitFinished(start.RunID, 1)
			if !reflect.DeepEqual(fin.MovedTipPushed, tt.want) {
				t.Errorf("moved_tip_pushed = %s, want %s", optionalBool(fin.MovedTipPushed), optionalBool(tt.want))
			}
			if !reflect.DeepEqual(fin.BranchMoved, tt.wantMoved) {
				t.Errorf("branch_moved = %s, want %s", optionalBool(fin.BranchMoved), optionalBool(tt.wantMoved))
			}
			if fin.Interrupted != tt.wantInterrupted {
				t.Errorf("interrupted = %v, want %v", fin.Interrupted, tt.wantInterrupted)
			}
			switch {
			case tt.wantError == "" && (fin.Error != nil || fin.Result == nil):
				t.Errorf("got %+v, want a result and no error", fin)
			case tt.wantError != "" && (fin.Error == nil || !strings.Contains(*fin.Error, tt.wantError)):
				t.Errorf("error = %v, want %q", fin.Error, tt.wantError)
			}
		})
	}
}

func optionalBool(b *bool) string {
	if b == nil {
		return "absent"
	}
	return strconv.FormatBool(*b)
}

func TestStartupDialogsAreAnswered(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\ndialogs=trust,bypass\n")
	if fin.Error != nil || fin.Result == nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("got %+v", fin)
	}
	out := g.srv.output(start.RunID)
	for _, want := range []string{"Quick", "WARNING:", "Claude Code v2.1.345", "agent start mode=ok"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q", want)
		}
	}
}

func TestThemePickerIsAnswered(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\ndialogs=theme\n")
	if fin.Error != nil || fin.Result == nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("got %+v", fin)
	}
	if out := g.srv.output(start.RunID); !strings.Contains(out, "Choose") || !strings.Contains(out, "agent start mode=ok") {
		t.Errorf("output %q", out)
	}
}

func TestMissingLoginEndsTheRun(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	_, fin := runOne(t, g, "mode=ok\ndialogs=login\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "the agent waits for input at start: ") || !strings.Contains(*fin.Error, "not logged in") || fin.TimedOut || fin.Result != nil {
		t.Fatalf("got %+v", fin)
	}
}

func TestMissingLoginAfterTheModeLineEndsTheRun(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	_, fin := runOne(t, g, "mode=ok\ndialogs=login_footer\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "the agent waits for input at start: ") || !strings.Contains(*fin.Error, "not logged in") || fin.TimedOut || fin.Result != nil {
		t.Fatalf("got %+v", fin)
	}
}

// A screen the adapter cannot read is no proof of a dead start: the start watch
// must not end the run. The timeout of the run does.
func TestScreenWithoutSessionIsNotEndedByTheStartWindow(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) { o.StartupWindow = 1 * time.Second })
	_, fin := runOne(t, g, "mode=ok\ndialogs=silent\n", func(s *wire.Start) { s.TimeoutSecs = 4 })
	if !fin.TimedOut || (fin.Error != nil && strings.Contains(*fin.Error, "waits for input at start")) {
		t.Fatalf("got %+v", fin)
	}
}

func TestSlowHealthyStartIsNotEnded(t *testing.T) {
	t.Parallel()
	g := newRig(t) // the default windows: 5 s of silence after the answer is far below the settle time
	_, fin := runOne(t, g, "mode=ok\ndialogs=trust_slow\n")
	if fin.Error != nil || fin.Result == nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("got %+v", fin)
	}
}

func TestPromptThatKeepsRedrawingEndsWhenTheWindowEnds(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) { o.StartupWindow = 3 * time.Second })
	_, fin := runOne(t, g, "mode=ok\ndialogs=unknown_redraw\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "the agent waits for input at start: ") || !strings.Contains(*fin.Error, "enter to confirm") || fin.TimedOut {
		t.Fatalf("got %+v error=%v", fin, *fin.Error)
	}
}

func TestStartupDialogThatStaysEndsTheRun(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) { o.StartupStuck = 3 * time.Second })
	_, fin := runOne(t, g, "mode=ok\ndialogs=trust_stuck\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "the agent waits for input at start") || !strings.Contains(*fin.Error, "still shown") || fin.TimedOut || fin.Result != nil {
		t.Fatalf("got %+v", fin)
	}
}

func TestUnknownPromptAtStartEndsTheRun(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	_, fin := runOne(t, g, "mode=ok\ndialogs=unknown\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "the agent waits for input at start: ") || !strings.Contains(*fin.Error, "Do you want to proceed?") || fin.TimedOut {
		t.Fatalf("got %+v", fin)
	}
}

// startUnderCleanup sends a cleanup that waits for a run that ignores SIGTERM,
// and then a start for the same task.
func startUnderCleanup(t *testing.T, g *rig) wire.Start {
	t.Helper()
	first := newStart("mode=stubborn\n")
	g.srv.send(first)
	g.srv.waitFor("output", func() bool { return strings.Contains(string(g.srv.received[first.RunID]), "cwd=") })
	g.srv.send(wire.Cleanup{Type: wire.TypeCleanup, TaskID: first.TaskID, TaskNumber: first.TaskNumber, Branch: first.Branch})
	second := newStart("mode=ok\n", func(s *wire.Start) { s.TaskID, s.Lease = first.TaskID, 2 })
	g.srv.send(second)
	return second
}

func TestStartForATaskUnderCleanupWaitsForIt(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.start()
	second := startUnderCleanup(t, g)
	fin := g.srv.waitFinished(second.RunID, 1)
	if fin.Error != nil || fin.Stopped || fin.Result == nil {
		t.Fatalf("got %+v", fin)
	}
	// The cleanup would remove a recording that the run had opened before it.
	if out := g.srv.output(second.RunID); !strings.Contains(out, "agent start mode=ok") {
		t.Errorf("output %q", out)
	}
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	cleaned := slices.Index(g.srv.frames, "cleanup_finished "+second.TaskID.String())
	started := slices.Index(g.srv.frames, "started "+second.RunID.String())
	if cleaned < 0 || started < cleaned {
		t.Fatalf("cleanup_finished at %d, started at %d in %v", cleaned, started, g.srv.frames)
	}
}

func TestStopEndsAStartThatWaitsForACleanup(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.start()
	second := startUnderCleanup(t, g)
	g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: second.RunID})
	if fin := g.srv.waitFinished(second.RunID, 1); !fin.Stopped || fin.Error != nil {
		t.Fatalf("got %+v", fin)
	}
}

func TestShutdownInterruptsAStartThatWaitsForACleanup(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.start()
	second := startUnderCleanup(t, g)
	// The runner takes frames in order: the answer to this cleanup says that it has the start.
	other := uuid.New()
	g.srv.send(wire.Cleanup{Type: wire.TypeCleanup, TaskID: other, TaskNumber: 99, Branch: "windkraft/99"})
	g.srv.waitFor("the other cleanup_finished", func() bool { return slices.Contains(g.srv.cleanupFinished, other) })
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
	if fin := g.srv.waitFinished(second.RunID, 1); !fin.Interrupted {
		t.Fatalf("got %+v", fin)
	}
}

func TestStartedComesBeforeFinishedAfterAReconnect(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.start()
	g.srv.waitConns(1)
	start := newStart("mode=noresult\n")
	// Refuse new connections, send the start and drop the connection at once: the run
	// starts and ends while nobody listens.
	g.srv.mu.Lock()
	g.srv.closeCode = 1011
	n := len(g.srv.conns)
	g.srv.mu.Unlock()
	g.srv.send(start)
	g.srv.dropCurrent()
	g.srv.waitFor("refused reconnects", func() bool { return len(g.srv.conns) >= n+3 })
	g.srv.mu.Lock()
	g.srv.closeCode = 0
	g.srv.mu.Unlock()
	g.srv.waitFinished(start.RunID, 1)
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	var order []string
	for _, f := range g.srv.frames {
		if strings.HasSuffix(f, start.RunID.String()) {
			order = append(order, strings.Fields(f)[0])
		}
	}
	if len(order) < 2 || order[0] != "started" || order[1] != "finished" {
		t.Fatalf("order of the frames: %v", order)
	}
}

func TestInitiativeRunUsesAScratchDirectoryAndPushesNothing(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start := newStart("mode=ok\n", func(s *wire.Start) {
		s.TaskID, s.TaskNumber, s.Branch, s.RepositoryURL, s.DefaultBranch = uuid.Nil, 0, "", "", ""
		s.InitiativeID, s.StepKey = uuid.New(), "converse"
	})
	g.start()
	g.srv.send(start)
	fin := g.srv.waitFinished(start.RunID, 1)
	if fin.ExitCode == nil || *fin.ExitCode != 0 || fin.Error != nil {
		t.Fatalf("finished = %+v", fin)
	}
	out := g.srv.output(start.RunID)
	if !strings.Contains(out, "--resume=false") || strings.Contains(out, "runner-env-leak=true") {
		t.Errorf("output:\n%s", out)
	}
	if got := remoteBranches(g); strings.TrimSpace(got) != "" {
		t.Errorf("a turn pushed a branch: %q", got)
	}
	if refs := g.ws.Runs(); len(refs) != 1 || refs[0].InitiativeID != start.InitiativeID {
		t.Fatalf("Runs = %+v", refs)
	}
	g.srv.ack(start.RunID)
	g.srv.waitFor("the scratch directory to go", func() bool { return len(g.ws.Runs()) == 0 })
}

func TestRecoveredInitiativeRunReportsItsResultWithoutAPush(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	initiativeID, runID := uuid.New(), uuid.New()
	p, err := g.ws.PrepareScratch(initiativeID, runID, "brief")
	if err != nil {
		t.Fatal(err)
	}
	result := `{"outcome":"questions","comment":"c","working_state":"s"}`
	if err := os.WriteFile(p.ResultFile, []byte(result), 0o600); err != nil {
		t.Fatal(err)
	}
	g.start()
	fin := g.srv.waitFinished(runID, 1)
	if fin.Error != nil || fin.Result == nil || *fin.Result != result {
		t.Fatalf("finished = %+v, want the result of the turn", fin)
	}
	if got := remoteBranches(g); strings.TrimSpace(got) != "" {
		t.Errorf("a recovered turn pushed a branch: %q", got)
	}
}

func TestVariablesOfTheRunnerFromTheHookDoNotReachTheAgent(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	hook := g.ws.Environ
	g.ws.Environ = func() []string {
		return append(hook(), "WINDKRAFT_RUNNER_FROM_HOOK=x", "OTEL_SERVICE_NAME=of-the-hook")
	}
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error != nil {
		t.Fatal(*fin.Error)
	}
	out := g.srv.output(start.RunID)
	if !strings.Contains(out, `otel-inherited="of-the-hook"`) {
		t.Fatalf("the agent did not get the environment of the hook:\n%s", out)
	}
	if !strings.Contains(out, "runner-env-leak=false") {
		t.Errorf("a variable of the runner reached the agent:\n%s", out)
	}
}

func TestAFinishedRunWithAnUnreadableRecordingKeepsItsResult(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		damage func(spool string) error
		size   int64
	}{
		"removed":        {damage: os.Remove, size: 0},
		"cut to 5 bytes": {damage: func(spool string) error { return os.Truncate(spool, 5) }, size: 5},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newRig(t)
			start, first := runOne(t, g, "mode=ok\n")
			if err := tc.damage(filepath.Join(mustRunDir(t, g, start), "output.spool")); err != nil {
				t.Fatal(err)
			}
			g.srv.forget(start.RunID)
			g.srv.dropCurrent()

			fin := g.srv.waitFinished(start.RunID, 2)
			if fin.OutputSize != tc.size || int64(len(g.srv.output(start.RunID))) != tc.size {
				t.Errorf("output size %d, received %d, want %d", fin.OutputSize, len(g.srv.output(start.RunID)), tc.size)
			}
			if fin.Error != nil || fin.Result == nil || first.Result == nil || *fin.Result != *first.Result {
				t.Errorf("finished = %+v, want the result of the run", fin)
			}
		})
	}
}

func TestRestartWithoutTheRecordingNamesTheSizeThatIsSent(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start, first := runOne(t, g, "mode=ok\n")
	spool := filepath.Join(mustRunDir(t, g, start), "output.spool")
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(spool); err != nil {
		t.Fatal(err)
	}
	g.srv.forget(start.RunID)
	r, err := runner.New(g.options)
	if err != nil {
		t.Fatal(err)
	}
	g.runner = r
	g.start()

	fin := g.srv.waitFinished(start.RunID, 2)
	if fin.OutputSize != 0 || g.srv.output(start.RunID) != "" {
		t.Errorf("output size %d, received %d, want 0", fin.OutputSize, len(g.srv.output(start.RunID)))
	}
	if fin.Result == nil || first.Result == nil || *fin.Result != *first.Result {
		t.Errorf("finished = %+v, want the result of the run", fin)
	}
}

func TestAnActiveRunWithAnUnreadableRecordingEnds(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	gate := filepath.Join(t.TempDir(), "never")
	start := newStart("mode=big\ngate=" + gate + "\n")
	g.start()
	g.srv.send(start)
	g.srv.waitFor("all output before the gate", func() bool {
		return strings.Contains(string(g.srv.received[start.RunID]), "line 004999")
	})
	if err := os.Remove(filepath.Join(mustRunDir(t, g, start), "output.spool")); err != nil {
		t.Fatal(err)
	}
	g.srv.forget(start.RunID)
	g.srv.dropCurrent()

	fin := g.srv.waitFinished(start.RunID, 1)
	if fin.Error == nil || !strings.Contains(*fin.Error, "the terminal output could not be read") {
		t.Fatalf("finished = %+v, want the read error", fin)
	}
	if fin.OutputSize != 0 || g.srv.output(start.RunID) != "" {
		t.Errorf("output size %d, received %d, want 0", fin.OutputSize, len(g.srv.output(start.RunID)))
	}
}

// onLog calls a function for every log line with the message, before the
// runner goes on.
type onLog struct {
	slog.Handler
	message string
	call    func()
}

func (h onLog) Handle(_ context.Context, r slog.Record) error {
	if strings.Contains(r.Message, h.message) {
		h.call()
	}
	return nil
}

func (h onLog) Enabled(context.Context, slog.Level) bool { return true }
func (h onLog) WithAttrs([]slog.Attr) slog.Handler       { return h }

func TestARecordingThatComesBackIsSentWhole(t *testing.T) {
	t.Parallel()
	var spool, away string
	var restored sync.Once
	g := newRig(t, func(o *runner.Options) {
		o.Logger = slog.New(onLog{Handler: slog.DiscardHandler, message: "trying again", call: func() {
			restored.Do(func() {
				if err := os.Rename(away, spool); err != nil {
					t.Error(err)
				}
			})
		}})
	})
	start, first := runOne(t, g, "mode=ok\n")
	whole := g.srv.output(start.RunID)
	spool = filepath.Join(mustRunDir(t, g, start), "output.spool")
	away = spool + ".away"
	if err := os.Rename(spool, away); err != nil {
		t.Fatal(err)
	}
	g.srv.forget(start.RunID)
	g.srv.dropCurrent()

	fin := g.srv.waitFinished(start.RunID, 2)
	if got := g.srv.output(start.RunID); got != whole || fin.OutputSize != first.OutputSize {
		t.Errorf("received %d bytes, output size %d, want %d", len(got), fin.OutputSize, first.OutputSize)
	}
}

// The finished frame names the commit of the task branch on the remote.
func TestFinishedCarriesThePushedCommit(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	wantTip := func(name string, fin wire.Finished, branch string) {
		t.Helper()
		tip := strings.TrimSpace(g.git(g.remote, "rev-parse", "refs/heads/"+branch))
		if fin.PushedCommit == nil || *fin.PushedCommit != tip {
			t.Errorf("%s: pushed_commit = %v, want %s", name, fin.PushedCommit, tip)
		}
	}
	first, fin := runOne(t, g, "mode=ok\n")
	wantTip("after a push", fin, first.Branch)

	next := func(brief string, change func(*wire.Start)) wire.Finished {
		t.Helper()
		start := newStart(brief, func(s *wire.Start) { s.TaskID = first.TaskID }, change)
		g.srv.send(start)
		return g.srv.waitFinished(start.RunID, 1)
	}
	wantTip("a step without push", next("mode=ok_no_commit\n", func(s *wire.Start) { s.Push = false }), first.Branch)

	// The agent pushed by itself and then left no result.
	worktree, err := g.ws.WorktreeDir(first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	g.git(worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: pushed by the agent")
	g.git(worktree, "push", "--quiet", "origin", "HEAD")
	failed := next("mode=noresult\n", func(*wire.Start) {})
	if failed.Result != nil {
		t.Fatalf("got %+v, want a failed run", failed)
	}
	wantTip("a failed run", failed, first.Branch)
}

func TestFinishedLeavesOutTheCommitOfABranchThatIsNotOnTheRemote(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	_, fin := runOne(t, g, "mode=ok_no_commit\n")
	if fin.PushedCommit != nil {
		t.Errorf("pushed_commit = %s, want none", *fin.PushedCommit)
	}
}

// An adapter has to say how its program runs: headless or in a terminal.
func TestAnAdapterWithoutAWayToRunFailsTheRun(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) {
		// The embedded interface hides the methods of agent.Terminal.
		o.Adapters = []agent.Adapter{struct{ agent.Adapter }{o.Adapters[0]}}
	})
	_, fin := runOne(t, g, "mode=noresult\n")
	want := "the adapter of claude names no way to run its program"
	if fin.Error == nil || *fin.Error != want {
		t.Fatalf("got %+v, want the error %q", fin, want)
	}
}

type unavailableBox struct {
	noBox
	reason string
}

func (b unavailableBox) Probe(context.Context) error { return errors.New(b.reason) }

func TestHelloCutsAtCharacters(t *testing.T) {
	t.Parallel()
	version, problem := strings.Repeat("x", 39), strings.Repeat("y", 499)
	reason := strings.Repeat("z", 999)
	g := newRig(t, func(o *runner.Options) {
		o.Version = version + "é"
		o.Boundary = unavailableBox{reason: reason + "🌍"}
		o.HostProblems = func(context.Context) []string { return []string{problem + "界"} }
	})
	g.start()
	g.srv.waitConns(1)
	h := g.srv.current().hello
	if h.Boundary == nil || h.Boundary.Reason != reason {
		t.Errorf("boundary %v", h.Boundary)
	}
	if h.Version != version || !slices.Equal(h.Problems, []string{problem}) {
		t.Errorf("version %q, problems %q", h.Version, h.Problems)
	}
}
