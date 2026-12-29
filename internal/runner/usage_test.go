// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// These tests start the fake agent in a pseudo terminal, which Windows does not offer.

package runner_test

import (
	"encoding/json"
	"os"
	"path/filepath"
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
