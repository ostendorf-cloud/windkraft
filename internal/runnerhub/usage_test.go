// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

func usageReport(at time.Time) *wire.Usage {
	cost := int64(250_000)
	return &wire.Usage{
		Requests: 2, CostedRequests: 1, InputTokens: 120, OutputTokens: 30, CacheReadTokens: 900, CacheCreationTokens: 40,
		CostMicros: 250_000, Models: []string{"claude-haiku-5-5", "claude-opus-5-5"},
		Events: []usage.Event{
			{RequestID: "req_1", Model: "claude-haiku-5-5", InputTokens: 20, OutputTokens: 10, CacheReadTokens: 400, CacheCreationTokens: 40, CostMicros: &cost, OccurredAt: at},
			{RequestID: "req_2", Model: "claude-opus-5-5", InputTokens: 100, OutputTokens: 20, CacheReadTokens: 500, OccurredAt: at},
		},
	}
}

func (e *env) sessionRun(s seeded) gen.Run {
	e.t.Helper()
	resp, data := e.get("/v1/sessions/"+s.SessionID.String(), true)
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("get the session: %d %s", resp.StatusCode, data)
	}
	var session gen.Session
	if err := json.Unmarshal(data, &session); err != nil {
		e.t.Fatalf("decode the session: %v\n%s", err, data)
	}
	if len(session.Runs) != 1 {
		e.t.Fatalf("runs = %d, want 1", len(session.Runs))
	}
	return session.Runs[0]
}

func (e *env) usageRows(run uuid.UUID) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), `SELECT count(*) FROM usage_events WHERE run_id = $1`, run).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// finish sends the finished frame and waits for the acknowledgment.
func finish(t *testing.T, e *env, c *client, f wire.Finished) {
	t.Helper()
	c.sendJSON(f)
	recv(t, e.reports.finished, "RunFinished")
	expect[*wire.FinishedAck](c)
}

func TestFinishedWithUsageStoresTheSumsAndTheRequests(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	if got := e.sessionRun(s); got.Usage != nil {
		t.Fatalf("a run without a report has usage %+v", got.Usage)
	}

	exit := 1
	frame := wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, Usage: usageReport(e.clock.Now())}
	finish(t, e, c, frame)

	run := e.sessionRun(s)
	if run.WeightedTokens == nil || *run.WeightedTokens != 365 {
		t.Fatalf("weighted usage %v", run.WeightedTokens)
	}
	got := run.Usage
	if got == nil {
		t.Fatal("the run has no usage")
	}
	// The request without a cost gets one from the list price of its model:
	// 100 x $4, 500 x $0.20 and 20 x $20 per million tokens.
	want := gen.RunUsage{
		Requests: 2, CostedRequests: 2, EstimatedRequests: 1, InputTokens: 120, OutputTokens: 30, CacheReadTokens: 900, CacheCreationTokens: 40,
		CostUsd: 0.2509, Models: []string{"claude-haiku-5-5", "claude-opus-5-5"}, Approximate: true,
	}
	if got.Requests != want.Requests || got.CostedRequests != want.CostedRequests ||
		got.EstimatedRequests != want.EstimatedRequests || got.InputTokens != want.InputTokens ||
		got.OutputTokens != want.OutputTokens || got.CacheReadTokens != want.CacheReadTokens ||
		got.CacheCreationTokens != want.CacheCreationTokens || got.CostUsd != want.CostUsd || !got.Approximate ||
		got.CacheShare == nil || *got.CacheShare != 900.0/1060 ||
		strings.Join(got.Models, ",") != strings.Join(want.Models, ",") {
		t.Errorf("usage = %+v, want %+v", *got, want)
	}
	if n := e.usageRows(s.RunID); n != 2 {
		t.Errorf("stored requests = %d, want 2", n)
	}

	// The same frame again, and another with other numbers: nothing changes.
	again := frame
	again.Usage = &wire.Usage{Requests: 50, InputTokens: 5000, Models: []string{"other"}}
	c.sendJSON(frame)
	expect[*wire.FinishedAck](c)
	c.sendJSON(again)
	expect[*wire.FinishedAck](c)
	if got := e.sessionRun(s).Usage; got == nil || got.Requests != 2 || got.InputTokens != 120 {
		t.Errorf("usage after the repeat = %+v", got)
	}
	if n := e.usageRows(s.RunID); n != 2 {
		t.Errorf("stored requests after the repeat = %d, want 2", n)
	}
}

func TestFinishedWithUsageOfAnUnknownModelStoresIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	report := &wire.Usage{
		Requests: 1, InputTokens: 120, OutputTokens: 30,
		Events: []usage.Event{{RequestID: "codex-1", InputTokens: 120, OutputTokens: 30, OccurredAt: e.clock.Now()}},
	}
	finish(t, e, c, wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, Usage: report})

	got := e.sessionRun(s).Usage
	if got == nil {
		t.Fatal("the run has no usage")
	}
	if got.Requests != 1 || got.CostedRequests != 0 || got.InputTokens != 120 || got.OutputTokens != 30 || got.Models == nil || len(got.Models) != 0 {
		t.Errorf("usage = %+v", *got)
	}
	if n := e.usageRows(s.RunID); n != 1 {
		t.Errorf("stored requests = %d, want 1", n)
	}
}

func TestFinishedWithoutUsageLeavesItNull(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	finish(t, e, c, wire.Finished{Type: wire.TypeFinished, RunID: s.RunID})
	resp, data := e.get("/v1/sessions/"+s.SessionID.String(), true)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), `"usage":null`) {
		t.Errorf("the run does not show usage null: %d %s", resp.StatusCode, data)
	}
}

func TestFinishedWithInvalidUsageStillFinishesTheRun(t *testing.T) {
	t.Parallel()
	tooMany := make([]string, usage.MaxModels+10)
	for i := range tooMany {
		tooMany[i] = "m"
	}
	for name, u := range map[string]*wire.Usage{
		"negative tokens":  {Requests: 1, InputTokens: -5},
		"negative cost":    {Requests: 1, CostMicros: -1},
		"more costed":      {Requests: 1, CostedRequests: 3},
		"empty model name": {Requests: 1, Models: []string{""}},
		"too long a model": {Requests: 1, Models: []string{strings.Repeat("m", usage.MaxModelLength+1)}},
		"event of no id":   {Requests: 1, Events: []usage.Event{{Model: "m"}}},
		"models cut, but a negative event": {
			Requests: 1, Models: tooMany,
			Events: []usage.Event{{RequestID: "a", Model: "m", OutputTokens: -1}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			s := e.seedRun(e.runnerID, "running")
			c, _ := e.connect(wire.Hello{Version: "1"})
			recv(t, e.reports.hellos, "hello")
			exit := 0
			finish(t, e, c, wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, ExitCode: &exit, Usage: u})
			if got := e.sessionRun(s).Usage; got != nil {
				t.Errorf("an invalid report was stored: %+v", got)
			}
			if n := e.usageRows(s.RunID); n != 0 {
				t.Errorf("stored requests = %d, want 0", n)
			}
			if !strings.Contains(e.logs.String(), "the report is not valid") {
				t.Errorf("the drop was not logged:\n%s", e.logs.String())
			}
		})
	}
}

func TestFinishedWithTooManyModelsAndEventsIsCut(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	models := make([]string, usage.MaxModels+10)
	for i := range models {
		models[i] = "model-" + strings.Repeat("x", i%5+1) + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	finish(t, e, c, wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, Usage: &wire.Usage{Requests: 5, Models: models}})
	if got := e.sessionRun(s).Usage; got == nil || len(got.Models) != usage.MaxModels {
		t.Errorf("usage = %+v, want %d models", got, usage.MaxModels)
	}
}

func TestExpireUsageDeletesOldRequestsAndKeepsTheSums(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, 0, func(o *runnerhub.Options) { o.UsageRetention = 48 * time.Hour })
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	now := e.clock.Now()
	report := usageReport(now)
	report.Events[0].OccurredAt = now.Add(-72 * time.Hour)
	finish(t, e, c, wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, Usage: report})
	if n := e.usageRows(s.RunID); n != 2 {
		t.Fatalf("stored requests = %d, want 2", n)
	}

	if err := e.hub.ExpireUsage(t.Context()); err != nil {
		t.Fatalf("ExpireUsage: %v", err)
	}
	if n := e.usageRows(s.RunID); n != 1 {
		t.Errorf("requests after the expiry = %d, want 1", n)
	}
	if got := e.sessionRun(s).Usage; got == nil || got.Requests != 2 || got.InputTokens != 120 {
		t.Errorf("the sums changed: %+v", got)
	}
}

func TestFinishedWithUnstorableUsage(t *testing.T) {
	for _, tc := range []struct {
		name       string
		constraint string
	}{
		{"clean text", ""},
		{"data error", "CHECK (usage_requests IS NULL OR 1 / (usage_requests - 2) > 0)"},
		{"constraint violation", "CHECK (usage_requests IS NULL)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newEnvWith(t, 0, func(o *runnerhub.Options) {
				o.Reports = engine.NewService(engine.Options{Pool: o.Pool, Bus: o.Bus, Logger: o.Logger}).Reports()
			})
			c, _ := e.connect(wire.Hello{Version: "1"})
			if tc.constraint != "" {
				e.exec("ALTER TABLE runs ADD CONSTRAINT unavailable " + tc.constraint)
			}
			s := e.seedRun(e.runnerID, "running")
			u := usageReport(e.clock.Now())
			u.Models[0] = "bad\x00model"
			u.Events[0].RequestID = "req\x001"
			u.Events[0].Model = u.Models[0]
			u.Events[0].QuerySource = "bad\x00source"
			u.Events[0].Speed = "bad\x00speed"
			for _, id := range []uuid.UUID{s.RunID, e.seedRun(e.runnerID, "running").RunID} {
				frame := wire.Finished{Type: wire.TypeFinished, RunID: id}
				if id == s.RunID {
					frame.Usage = u
				}
				c.sendJSON(frame)
				if ack := expect[*wire.FinishedAck](c); ack.RunID != id {
					t.Fatalf("ack for %v, want %v", ack.RunID, id)
				}
			}
			r := e.sessionRun(s)
			if r.EndedAt == nil {
				t.Fatal("run still open")
			}
			if tc.constraint != "" {
				if r.Usage != nil || e.usageRows(s.RunID) != 0 {
					t.Fatal("partial usage stored")
				}
				return
			}
			if r.WeightedTokens == nil || *r.WeightedTokens != 365 || r.Usage == nil || strings.Join(r.Usage.Models, ",") != "claude-opus-5-5" || e.usageRows(s.RunID) != 2 {
				t.Fatalf("usage after cleaning: %+v", r.Usage)
			}
		})
	}
}

func TestFinishedRetriesUsageBeforeAcknowledging(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	e.exec("ALTER TABLE usage_events RENAME TO unavailable")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	frame := wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, Usage: usageReport(e.clock.Now()), StoppedByTokenLimit: true}
	c.sendJSON(frame)
	recv(t, e.reports.disconnected, "failed write")
	select {
	case <-e.reports.finished:
		t.Fatal("finished before storing usage")
	default:
	}
	e.exec("ALTER TABLE unavailable RENAME TO usage_events")
	c, _ = e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	finish(t, e, c, frame)
	if r := e.sessionRun(s); r.WeightedTokens == nil || *r.WeightedTokens != 365 || e.usageRows(s.RunID) != 2 {
		t.Fatal("usage missing or repeated")
	}
}

func TestStartedReportsTokenTiming(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name    string
		enabled *bool
		lease   int64
		want    gen.RunTokenCheck
	}{
		{"legacy", nil, 4, gen.RunTokenCheckCompletion},
		{"off", &no, 4, gen.RunTokenCheckUnavailable},
		{"watching", &yes, 4, gen.RunTokenCheckLive},
		{"stale", &yes, 3, gen.RunTokenCheckCompletion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			s := e.seedRun(e.runnerID, "running")
			e.exec("UPDATE runs SET run_stop_tokens=20 WHERE id=$1", s.RunID)
			e.exec("UPDATE tasks SET current_run_id=$1,lease=4 WHERE id=$2", s.RunID, s.TaskID)
			c, _ := e.connect(wire.Hello{Version: "1"})
			recv(t, e.reports.hellos, "hello")
			if tc.enabled != nil {
				e.exec("ALTER TABLE runs ADD CONSTRAINT unavailable CHECK (usage_enabled IS NULL)")
			}
			c.sendJSON(wire.Started{Type: wire.TypeStarted, RunID: s.RunID, Lease: 4, UsageEnabled: tc.enabled})
			if tc.enabled == nil {
				recv(t, e.reports.startedLease, "legacy start")
			} else {
				recv(t, e.reports.disconnected, "failed timing write")
				e.exec("ALTER TABLE runs DROP CONSTRAINT unavailable")
				e.connect(wire.Hello{Version: "1", Runs: []wire.RunReport{{
					RunID: s.RunID, State: wire.RunRunning, Lease: tc.lease, UsageEnabled: tc.enabled,
				}}})
				recv(t, e.reports.hellos, "reconnected")
			}
			if r := e.sessionRun(s); r.TokenCheck == nil || *r.TokenCheck != tc.want {
				t.Fatalf("timing %v, want %v", r.TokenCheck, tc.want)
			}
		})
	}
}
