// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

func TestRefusedFrameReachesTheEngineAndIsCounted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "starting")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	c.sendJSON(wire.Refused{Type: wire.TypeRefused, RunID: s.RunID, Reason: "the required plugin skills@market is not loaded"})
	got := recv(t, e.reports.refused, "RunRefused")
	if got.RunnerID != e.runnerID || got.RunID != s.RunID || got.Reason != "the required plugin skills@market is not loaded" {
		t.Errorf("RunRefused = %+v", got)
	}
	recv(t, e.handled, "the frame to be handled")

	want := `
# HELP windkraft_runner_refused_runs_total Runs a runner refused to start because its host or the repository failed the preflight. Per process.
# TYPE windkraft_runner_refused_runs_total counter
windkraft_runner_refused_runs_total{runner="r1"} 1
`
	col := runnerhub.NewMetricsCollector(e.hub)
	if err := testutil.CollectAndCompare(col, strings.NewReader(want), "windkraft_runner_refused_runs_total"); err != nil {
		t.Errorf("counter differs: %v", err)
	}
}

func TestRefusedReasonIsCleaned(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "starting")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	c.sendJSON(wire.Refused{Type: wire.TypeRefused, RunID: s.RunID, Reason: "a\x00b" + strings.Repeat("é", 3000)})
	got := recv(t, e.reports.refused, "RunRefused")
	if strings.ContainsRune(got.Reason, 0) || len([]rune(got.Reason)) != wire.MaxRefusedReason || !strings.HasPrefix(got.Reason, "abé") {
		t.Errorf("reason has %d characters, starts %q", len([]rune(got.Reason)), got.Reason[:6])
	}
}

func TestRefusedFrameIsIgnoredWhenItIsNotValid(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other, _ := e.addRunner("other", true)
	foreign := e.seedRun(other, "starting")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	// No run, an unknown run, and a run of another runner.
	c.sendJSON(wire.Refused{Type: wire.TypeRefused, Reason: "no run"})
	recv(t, e.handled, "the frame without a run")
	c.sendJSON(wire.Refused{Type: wire.TypeRefused, RunID: uuid.New(), Reason: "unknown"})
	recv(t, e.handled, "the frame of an unknown run")
	c.sendJSON(wire.Refused{Type: wire.TypeRefused, RunID: foreign.RunID, Reason: "foreign"})
	recv(t, e.handled, "the frame of a foreign run")
	noRecv(t, e.reports.refused, "a call for an invalid refused frame")

	// A text that is no refused frame closes nothing: the connection still works.
	e.heartbeat(c, goodMetrics())
}

func TestRefusedFrameTheEngineIgnoresIsNotCounted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	e.reports.refuseIgnored = true
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	c.sendJSON(wire.Refused{Type: wire.TypeRefused, RunID: s.RunID, Reason: "late"})
	recv(t, e.reports.refused, "RunRefused")
	recv(t, e.handled, "the frame to be handled")
	col := runnerhub.NewMetricsCollector(e.hub)
	if n := testutil.CollectAndCount(col, "windkraft_runner_refused_runs_total"); n != 0 {
		t.Errorf("series = %d, want none", n)
	}
}

func TestHelloClearsTheRefusal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if _, err := e.pool.Exec(t.Context(), `UPDATE runners SET refused_reason = 'git cannot sign', refused_until = now() + interval '10 minutes' WHERE id = $1`, e.runnerID); err != nil {
		t.Fatal(err)
	}
	e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	var reason *string
	var until *time.Time
	if err := e.pool.QueryRow(t.Context(), `SELECT refused_reason, refused_until FROM runners WHERE id = $1`, e.runnerID).Scan(&reason, &until); err != nil {
		t.Fatal(err)
	}
	if reason != nil || until != nil {
		t.Errorf("after the hello: reason %v, until %v", reason, until)
	}
}

func TestTheHostFailureAndTheReadyFrameReachTheEngine(t *testing.T) {
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "starting")
	c, _ := e.connect(wire.Hello{Version: "1", ReadyCheck: true})
	recv(t, e.reports.hellos, "hello")

	const repository = "https://github.com/acme/shop"
	c.sendJSON(wire.Refused{Type: wire.TypeRefused, RunID: s.RunID, Reason: "r", Host: &wire.HostFailure{Cause: gen.Login, RepositoryURL: repository, Push: true}})
	got := recv(t, e.reports.refused, "RunRefused")
	if got.Host == nil || *got.Host != (engine.HostFailure{Cause: gen.Login, RepositoryURL: repository, Push: true}) {
		t.Errorf("host = %+v", got.Host)
	}

	// A cause nobody knows is none, and an address that is no repository is left out.
	c.sendJSON(wire.Refused{Type: wire.TypeRefused, RunID: s.RunID, Reason: "r", Host: &wire.HostFailure{Cause: "mood"}})
	if got := recv(t, e.reports.refused, "RunRefused"); got.Host != nil {
		t.Errorf("host of an unknown cause = %+v", got.Host)
	}
	c.sendJSON(wire.Refused{Type: wire.TypeRefused, RunID: s.RunID, Reason: "r", Host: &wire.HostFailure{Cause: gen.Network, RepositoryURL: "--upload-pack=x"}})
	if got := recv(t, e.reports.refused, "RunRefused"); got.Host == nil || got.Host.RepositoryURL != "" {
		t.Errorf("host = %+v", got.Host)
	}

	c.sendJSON(wire.Ready{Type: wire.TypeReady})
	if id := recv(t, e.reports.ready, "RunnerReady"); id != e.runnerID {
		t.Errorf("ready runner = %s", id)
	}
}

func TestTheStateNotReadySurvivesAReconnectOfARunnerThatChecks(t *testing.T) {
	e := newEnv(t)
	e.exec(`UPDATE runners SET not_ready_cause = 'login', not_ready_reason = 'r', not_ready_since = now(),
		not_ready_repository_url = 'https://github.com/acme/shop', not_ready_push = true WHERE id = $1`, e.runnerID)

	c, welcome := e.connect(wire.Hello{Version: "1", ReadyCheck: true})
	recv(t, e.reports.hellos, "hello")
	want := wire.NotReadyCheck{RepositoryURL: "https://github.com/acme/shop", Push: true}
	if welcome.NotReady == nil || *welcome.NotReady != want {
		t.Fatalf("welcome.not_ready = %+v", welcome.NotReady)
	}
	_ = c

	// A runner that cannot check itself must not stay in the state.
	_, welcome = e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	if welcome.NotReady != nil {
		t.Errorf("welcome.not_ready = %+v", welcome.NotReady)
	}
	var n int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM runners WHERE not_ready_since IS NOT NULL OR not_ready_cause IS NOT NULL`).Scan(&n); err != nil || n != 0 {
		t.Errorf("runners in the state = %d, %v", n, err)
	}
}

func TestTheRepositoryFlagReachesTheEngine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "starting")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	c.sendJSON(wire.Refused{Type: wire.TypeRefused, RunID: s.RunID, Reason: "r", Repository: true})
	if got := recv(t, e.reports.refused, "RunRefused"); !got.Repository {
		t.Errorf("RunRefused = %+v", got)
	}
}

func TestHelloClearsTheRefusedProjectsOfTheRunnerOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other, _ := e.addRunner("other", true)
	e.seedRun(e.runnerID, "starting")
	e.exec(`INSERT INTO runner_project_refusals (runner_id, project_id, reason, refused_until)
		SELECT r.id, p.id, 'mise install failed', now() + interval '10 minutes' FROM runners r, projects p`)
	e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	var left []uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT array_agg(runner_id) FROM runner_project_refusals`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0] != other {
		t.Errorf("refusals left of %v, want only %v", left, other)
	}
}
