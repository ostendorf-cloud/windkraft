// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// These tests start the fake agent in a pseudo terminal, which Windows does not offer.

package runner_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

func withUsage(o *runner.Options) { o.Usage, o.UsageGrace = true, time.Second }

// wantUsage checks the sums of the fake agent that exports three requests and
// that nothing of the account or the prompt is in the frame.
func wantUsage(t *testing.T, fin wire.Finished) {
	t.Helper()
	u := fin.Usage
	if u == nil {
		t.Fatalf("the finished frame has no usage: %+v", fin)
	}
	if u.Requests != 3 || u.CostedRequests != 3 || u.InputTokens != 300 || u.OutputTokens != 30 ||
		u.CacheReadTokens != 3000 || u.CacheCreationTokens != 15 || u.CostMicros != 30000 || len(u.Events) != 3 {
		t.Errorf("usage %+v", u)
	}
	if len(u.Models) != 1 || u.Models[0] != "claude-fake-1" {
		t.Errorf("models %v", u.Models)
	}
	data, err := json.Marshal(fin)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"person@example.invalid", "secret prompt", "00000000-0000-4000-8000-000000000004", "user.email"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("the frame holds %q", secret)
		}
	}
}

func TestUsageReachesTheFinishedFrameAtEveryEnd(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAME", "of-the-host")
	for _, tt := range []struct {
		name, brief string
		opts        []startOption
		check       func(*testing.T, wire.Finished)
	}{
		{"result", "mode=ok\nexport=3\n", nil, func(t *testing.T, f wire.Finished) {
			if f.Result == nil || f.Error != nil {
				t.Errorf("frame %+v", f)
			}
		}},
		{"exit code 1 without a result", "mode=exit1\nexport=3\n", nil, func(t *testing.T, f wire.Finished) {
			if f.ExitCode == nil || *f.ExitCode != 1 || f.Result != nil {
				t.Errorf("frame %+v", f)
			}
		}},
		{"timeout", "mode=hang\nexport=3\n", []startOption{func(s *wire.Start) { s.TimeoutSecs = 2 }}, func(t *testing.T, f wire.Finished) {
			if !f.TimedOut {
				t.Errorf("frame %+v", f)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newRig(t, withUsage)
			start, fin := runOne(t, g, tt.brief, tt.opts...)
			tt.check(t, fin)
			wantUsage(t, fin)
			out := g.srv.output(start.RunID)
			for _, want := range []string{"otel-endpoint-set=true", `otel-inherited=""`, "export status=200"} {
				if !strings.Contains(out, want) {
					t.Errorf("the output lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

func TestRunWithoutAnExportHasNoUsage(t *testing.T) {
	t.Parallel()
	g := newRig(t, withUsage)
	_, fin := runOne(t, g, "mode=ok\n")
	if fin.Usage != nil || fin.Result == nil {
		t.Fatalf("frame %+v", fin)
	}
}

func TestUsageCollectionOffLeavesTheEnvironmentAlone(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAME", "of-the-host")
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\nexport=3\n")
	if fin.Usage != nil {
		t.Errorf("usage %+v", fin.Usage)
	}
	out := g.srv.output(start.RunID)
	for _, want := range []string{"otel-endpoint-set=false", `otel-inherited="of-the-host"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
}

func TestRestartReportsTheUsageOfTheRun(t *testing.T) {
	t.Parallel()
	g := newRig(t, withUsage)
	taskID, runID := uuid.New(), uuid.New()
	dir, err := g.ws.RunDir(taskID, runID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cost := int64(500)
	var lines []byte
	for _, id := range []string{"req_1", "req_2"} {
		line, _ := json.Marshal(usage.Event{RequestID: id, Model: "claude-fake-1", InputTokens: 10, OutputTokens: 1, CostMicros: &cost, OccurredAt: time.Now()})
		lines = append(lines, append(line, '\n')...)
	}
	if err := os.WriteFile(filepath.Join(dir, "usage.jsonl"), lines, 0o600); err != nil {
		t.Fatal(err)
	}
	g.start()
	fin := g.srv.waitFinished(runID, 1)
	if fin.Error == nil || !strings.Contains(*fin.Error, "restarted") {
		t.Fatalf("frame %+v", fin)
	}
	if u := fin.Usage; u == nil || u.Requests != 2 || u.InputTokens != 20 || u.CostMicros != 1000 || len(u.Events) != 2 {
		t.Fatalf("usage %+v", u)
	}
}

func TestTokenStopDeliversCommitWithoutResult(t *testing.T) {
	for _, allow := range []bool{true, false} {
		g := newRig(t, withUsage)
		g.srv.mu.Lock()
		g.srv.confirmAnswer = func(wire.Confirm) bool { return allow }
		g.srv.mu.Unlock()
		start, fin := runOne(t, g, "mode=commit_export\nexport=3\n", func(s *wire.Start) { s.RunWarningTokens = 100; s.RunStopTokens = 200; s.TimeoutSecs = 10 })
		g.srv.mu.Lock()
		if len(g.srv.warnings) != 1 || g.srv.warnings[0].Used != 206 || g.srv.warnings[0].RunID != start.RunID {
			t.Errorf("warnings %+v", g.srv.warnings)
		}
		g.srv.mu.Unlock()
		if !fin.StoppedByTokenLimit || fin.WarningTokensUsed != 206 || fin.Result != nil || fin.TimedOut {
			t.Fatalf("expected live stop: %+v", fin)
		}
		wantUsage(t, fin)
		if !allow {
			if fin.Error == nil || !strings.Contains(*fin.Error, "did not confirm") || strings.Contains(remoteBranches(g), start.Branch) {
				t.Fatal("unconfirmed push must stay blocked")
			}
			continue
		}
		if fin.Error != nil || fin.Pushed == nil || !*fin.Pushed || fin.VerifiedPush == "" || strings.TrimSpace(g.git(g.remote, "rev-parse", "refs/heads/"+start.Branch)) != fin.VerifiedPush {
			t.Fatalf("unverified push %+v", fin)
		}
	}
}

func TestRecoverTokenStopSettlesPush(t *testing.T) {
	for _, tc := range []struct {
		name        string
		push, allow bool
	}{{"accepted", true, true}, {"refused", true, false}, {"read only", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := newRig(t, withUsage)
			start, _ := runOne(t, g, "mode=ok_no_commit\nexport=3\n", func(s *wire.Start) { s.Push = tc.push })
			if err := g.stop(); err != nil {
				t.Fatal(err)
			}
			dir, err := g.ws.RunDir(start.TaskID, start.RunID)
			if err != nil {
				t.Fatal(err)
			}
			work, err := g.ws.WorktreeDir(start.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.push {
				g.git(work, "commit", "--quiet", "--allow-empty", "-m", "feat: saved work")
			}
			for _, file := range []string{"finished.json", "acked"} {
				if err := os.Remove(filepath.Join(dir, file)); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, "run.json")
			data, err := fs.ReadFile(os.DirFS(dir), "run.json")
			if err != nil {
				t.Fatal(err)
			}
			var meta map[string]any
			if err := json.Unmarshal(data, &meta); err != nil {
				t.Fatal(err)
			}
			meta["stopped_by_token_limit"] = true
			meta["warning_tokens_used"] = 206
			data, err = json.Marshal(meta)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			next := newRig(t, func(o *runner.Options) { o.Workspace = g.ws })
			next.srv.confirmAnswer = func(wire.Confirm) bool { return tc.allow }
			next.start()
			fin := next.srv.waitFinished(start.RunID, 1)
			if !fin.StoppedByTokenLimit || fin.Interrupted || fin.WarningTokensUsed != 206 || fin.Result != nil {
				t.Fatalf("lost stop %+v", fin)
			}
			if tc.allow {
				tip := strings.TrimSpace(g.git(work, "rev-parse", "HEAD"))
				if fin.Error != nil || fin.VerifiedPush != tip || fin.PushedCommit == nil || *fin.PushedCommit != tip || strings.TrimSpace(g.git(g.remote, "rev-parse", "refs/heads/"+start.Branch)) != tip {
					t.Fatalf("unsettled push %+v", fin)
				}
			} else if fin.VerifiedPush != "" || (fin.Error != nil) != tc.push || tc.push && !strings.Contains(*fin.Error, "did not confirm") {
				t.Fatalf("unexpected delivery %+v", fin)
			}
		})
	}
}

func TestReconnectSendsWarningBeforeFinish(t *testing.T) {
	t.Parallel()
	g := newRig(t, withUsage)
	g.start()
	g.srv.waitConns(1)
	start := newStart("mode=hang\nexport=3\n")
	start.RunWarningTokens, start.RunStopTokens = 100, 500
	g.srv.mu.Lock()
	g.srv.closeCode = 1011
	g.srv.mu.Unlock()
	g.srv.send(start)
	g.srv.dropCurrent()
	dir, err := g.ws.RunDir(start.TaskID, start.RunID)
	if err != nil {
		t.Fatal(err)
	}
	g.srv.waitFor("usage while disconnected", func() bool {
		data, _ := fs.ReadFile(os.DirFS(dir), "usage.jsonl")
		return len(g.srv.conns) >= 4 && len(data) > 0
	})
	g.srv.mu.Lock()
	g.srv.closeCode = 0
	g.srv.mu.Unlock()
	// The one export also crosses the stop limit, so the end follows the warning at once.
	g.srv.waitFinished(start.RunID, 1)
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if len(g.srv.warnings) != 1 || g.srv.warnings[0].Used != 206 {
		t.Fatalf("warnings = %+v, want one with 206 used tokens", g.srv.warnings)
	}
	warned := slices.Index(g.srv.frames, "token_warning "+start.RunID.String())
	finished := slices.Index(g.srv.frames, "finished "+start.RunID.String())
	if warned < 0 || warned > finished {
		t.Fatalf("warning at %d, end at %d in %v", warned, finished, g.srv.frames)
	}
}

func TestReconnectReportsUsageBeforeWarning(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "disabled"
		if enabled {
			name = "live"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newRig(t, func(o *runner.Options) { o.Usage = enabled })
			g.start()
			start := newStart("mode=hang\n")
			start.Lease = 4
			start.RunStopTokens = 500
			g.srv.send(start)
			g.srv.waitFor("start", func() bool { return g.srv.started[start.RunID] == 1 })
			g.srv.dropCurrent()
			g.srv.waitConns(2)
			g.srv.mu.Lock()
			defer g.srv.mu.Unlock()
			runs := g.srv.conns[1].hello.Runs
			if len(runs) != 1 || runs[0].RunID != start.RunID || runs[0].State != wire.RunRunning ||
				runs[0].Lease != start.Lease || runs[0].UsageEnabled == nil || *runs[0].UsageEnabled != enabled {
				t.Fatalf("reconnected runs = %+v, want lease 4 and usage enabled = %t", runs, enabled)
			}
		})
	}
}
