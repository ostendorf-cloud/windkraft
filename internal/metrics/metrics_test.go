// SPDX-License-Identifier: Elastic-2.0

package metrics_test

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/metrics"
)

type fixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	project uuid.UUID
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.t.Context(), sql, args...); err != nil {
		f.t.Fatalf("exec %q: %v", sql, err)
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool, err := db.Connect(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	f := &fixture{t: t, pool: pool}
	var wf uuid.UUID
	if err := pool.QueryRow(t.Context(), `INSERT INTO workflows (name, document) VALUES ('flow', '{"steps":[{"key":"build","name":"Build","type":"agent","agent":{"prompt":"x"},"outcomes":[{"key":"ok","to":"next"}]}]}') RETURNING id`).Scan(&wf); err != nil {
		t.Fatalf("workflow: %v", err)
	}
	if err := pool.QueryRow(t.Context(), `INSERT INTO projects (name, repository_url, workflow_id) VALUES ('shop', 'https://github.com/example/shop', $1) RETURNING id`, wf).Scan(&f.project); err != nil {
		t.Fatalf("project: %v", err)
	}
	return f
}

// task inserts a task. stepAge is how long ago it entered its step.
func (f *fixture) task(state, status, reason string, stepAge time.Duration) uuid.UUID {
	f.t.Helper()
	var id uuid.UUID
	err := f.pool.QueryRow(f.t.Context(),
		`INSERT INTO tasks (project_id, title, state, step_key, step_status, step_entered_at, attention_reason, created_by)
		 VALUES ($1, 'task', $2, NULLIF($3, ''), NULLIF($3, ''), CASE WHEN $3 <> '' THEN now() - make_interval(secs => $5) END,
		         NULLIF($4, ''), 'agent') RETURNING id`,
		f.project, state, status, reason, stepAge.Seconds()).Scan(&id)
	if err != nil {
		f.t.Fatalf("insert task %s/%s: %v", state, status, err)
	}
	return id
}

func (f *fixture) runner(enabled bool) uuid.UUID {
	f.t.Helper()
	var id uuid.UUID
	name := uuid.NewString()[:8]
	if err := f.pool.QueryRow(f.t.Context(),
		`INSERT INTO runners (name, enabled, token_hash) VALUES ($1, $2, decode(md5($1) || md5($1), 'hex')) RETURNING id`,
		name, enabled).Scan(&id); err != nil {
		f.t.Fatalf("insert runner: %v", err)
	}
	return id
}

func (f *fixture) run(task, runner uuid.UUID, state, failure string) {
	f.t.Helper()
	var session uuid.UUID
	if err := f.pool.QueryRow(f.t.Context(),
		`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model, ended)
		 VALUES ($1, 'build', 'Build', $2, 'p', 'claude', 'sonnet', true) RETURNING id`, task, runner).Scan(&session); err != nil {
		f.t.Fatalf("insert session: %v", err)
	}
	f.exec(`INSERT INTO runs (session_id, attempt, state, failure, started_at, ended_at, account)
	        VALUES ($1, 1, $2, NULLIF($3, ''), CASE WHEN $2 <> 'starting' THEN now() END, CASE WHEN $2 NOT IN ('starting', 'running') THEN now() END, 'a')`,
		session, state, failure)
}

func gather(t *testing.T, d *metrics.Domain, f *fixture, connected int) *prometheus.Registry {
	t.Helper()
	reg := prometheus.NewRegistry()
	d.Register(reg, f.pool, func() []engine.ConnectedRunner { return make([]engine.ConnectedRunner, connected) })
	return reg
}

func TestCollectorReadsTheDatabase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.task("new", "", "", 0)
	f.task("active", "waiting", "", 10*time.Minute)
	f.task("active", "waiting", "", 5*time.Minute)
	f.task("active", "running", "", 0)
	f.task("needs_attention", "", "run_failed", 0)
	f.task("needs_attention", "", "run_failed", 0)
	f.task("needs_attention", "", "runner_lost", 0)
	r1, paused := f.runner(true), f.runner(false)
	// A paused runner does not count, also before the next tick ends its report.
	f.exec(`UPDATE runners SET disconnected_since = now(), disconnected_audience = 'person' WHERE id IN ($1, $2)`, r1, paused)
	// Nor does a runner outside its hours.
	f.exec(`UPDATE runners SET outside_hours_until = now() + interval '1 hour', disconnected_since = now(), disconnected_audience = 'person' WHERE id = $1`, f.runner(true))
	task := f.task("done", "", "", 0)
	f.run(task, r1, "succeeded", "")
	f.run(task, r1, "failed", "exit_code")
	f.run(task, r1, "failed", "exit_code")
	f.run(task, r1, "running", "")

	d := metrics.NewDomain(slog.New(slog.DiscardHandler))
	reg := gather(t, d, f, 1)

	want := `
# HELP windkraft_tasks Tasks by state and step status. The step status is empty outside active.
# TYPE windkraft_tasks gauge
windkraft_tasks{state="active",step_status="running"} 1
windkraft_tasks{state="active",step_status="waiting"} 2
windkraft_tasks{state="done",step_status=""} 1
windkraft_tasks{state="needs_attention",step_status=""} 3
windkraft_tasks{state="new",step_status=""} 1
# HELP windkraft_tasks_needing_attention Tasks that need attention, by reason.
# TYPE windkraft_tasks_needing_attention gauge
windkraft_tasks_needing_attention{reason="run_failed"} 2
windkraft_tasks_needing_attention{reason="runner_lost"} 1
# HELP windkraft_runs All stored runs by state and failure. The failure is empty except for failed runs. Use increase() for rates.
# TYPE windkraft_runs gauge
windkraft_runs{failure="",state="running"} 1
windkraft_runs{failure="",state="succeeded"} 1
windkraft_runs{failure="exit_code",state="failed"} 2
# HELP windkraft_runners Registered runners by enabled.
# TYPE windkraft_runners gauge
windkraft_runners{enabled="false"} 1
windkraft_runners{enabled="true"} 2
# HELP windkraft_runners_connected Runners connected to this process. Sum it over the server processes.
# TYPE windkraft_runners_connected gauge
windkraft_runners_connected 1
# HELP windkraft_runners_disconnected Runners that take work and have had no connection for more than 10 minutes.
# TYPE windkraft_runners_disconnected gauge
windkraft_runners_disconnected 1
# HELP windkraft_metrics_scrape_error 1 when the database could not be read for the last scrape.
# TYPE windkraft_metrics_scrape_error gauge
windkraft_metrics_scrape_error 0
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want),
		"windkraft_tasks", "windkraft_tasks_needing_attention", "windkraft_runs", "windkraft_runners",
		"windkraft_runners_connected", "windkraft_runners_disconnected", "windkraft_metrics_scrape_error"); err != nil {
		t.Error(err)
	}

	// The age is on the clock of the database, so compare a range.
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	ages := map[string]float64{}
	for _, mf := range families {
		if mf.GetName() != "windkraft_oldest_waiting_task_age_seconds" {
			continue
		}
		for _, m := range mf.GetMetric() {
			ages[m.GetLabel()[0].GetValue()] = m.GetGauge().GetValue()
		}
	}
	if a := ages["waiting"]; a < 600 || a > 660 {
		t.Errorf("oldest waiting = %v, want about 600", a)
	}
	if a, ok := ages["waiting_for_person"]; !ok || a != 0 {
		t.Errorf("oldest waiting for a person = %v (%v), want 0", a, ok)
	}
}

func TestOldestWaitForAPersonCountsFromTheOpenRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// The step is two hours old, the question was asked ten minutes ago.
	withRequest := f.task("active", "waiting_for_person", "", 2*time.Hour)
	f.exec(`INSERT INTO human_requests (task_id, step_key, kind, outcomes, created_at) VALUES ($1, 'build', 'answers', '{ok}', now() - interval '10 minutes')`, withRequest)
	// A task without a request falls back to the step: 30 minutes.
	f.task("active", "waiting_for_person", "", 30*time.Minute)

	d := metrics.NewDomain(nil)
	reg := gather(t, d, f, 0)
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var got float64 = -1
	for _, mf := range families {
		if mf.GetName() == "windkraft_oldest_waiting_task_age_seconds" {
			for _, m := range mf.GetMetric() {
				if m.GetLabel()[0].GetValue() == "waiting_for_person" {
					got = m.GetGauge().GetValue()
				}
			}
		}
	}
	// The oldest is the task without a request: 30 minutes, not 2 hours.
	if got < 1800 || got > 1860 {
		t.Errorf("oldest waiting for a person = %v, want about 1800", got)
	}
}

func TestCollectorReportsADatabaseError(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.pool.Close() // Every query fails now.

	logs := &strings.Builder{}
	d := metrics.NewDomain(slog.New(slog.NewTextHandler(logs, nil)))
	reg := gather(t, d, f, 2)
	want := `
# HELP windkraft_metrics_scrape_error 1 when the database could not be read for the last scrape.
# TYPE windkraft_metrics_scrape_error gauge
windkraft_metrics_scrape_error 1
# HELP windkraft_runners_connected Runners connected to this process. Sum it over the server processes.
# TYPE windkraft_runners_connected gauge
windkraft_runners_connected 2
`
	for range 2 {
		if err := testutil.GatherAndCompare(reg, strings.NewReader(want), "windkraft_metrics_scrape_error", "windkraft_runners_connected"); err != nil {
			t.Error(err)
		}
	}
	if n := strings.Count(logs.String(), "metrics: read the database"); n != 1 {
		t.Errorf("warnings = %d, want 1 for the streak: %s", n, logs)
	}
	if n := testutil.CollectAndCount(reg, "windkraft_tasks"); n != 0 {
		t.Errorf("windkraft_tasks has %d series after an error", n)
	}
}

func TestHistograms(t *testing.T) {
	t.Parallel()
	d := metrics.NewDomain(nil)
	reg := prometheus.NewRegistry()
	reg.MustRegister(histogramsOnly{d})
	d.RunEnded("claude", "failed", 90*time.Second)
	d.RunStarted("claude", 3*time.Second)
	d.PersonWaitEnded("answered", 2*time.Hour)

	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]uint64{}
	for _, mf := range families {
		for _, m := range mf.GetMetric() {
			counts[mf.GetName()] += m.GetHistogram().GetSampleCount()
			for _, l := range m.GetLabel() {
				if strings.Contains(l.GetValue(), "-") && len(l.GetValue()) > 30 {
					t.Errorf("label %s=%s looks like an ID", l.GetName(), l.GetValue())
				}
			}
		}
	}
	for _, name := range []string{"windkraft_run_duration_seconds", "windkraft_queue_wait_seconds", "windkraft_person_wait_seconds"} {
		if counts[name] != 1 {
			t.Errorf("%s count = %d, want 1 (%v)", name, counts[name], fmt.Sprint(counts))
		}
	}
}

// histogramsOnly registers the histograms of a Domain without a database.
type histogramsOnly struct{ d *metrics.Domain }

func (h histogramsOnly) Describe(ch chan<- *prometheus.Desc) { h.d.DescribeHistograms(ch) }
func (h histogramsOnly) Collect(ch chan<- prometheus.Metric) { h.d.CollectHistograms(ch) }

func TestOrchestratorCounters(t *testing.T) {
	t.Parallel()
	d := metrics.NewDomain(slog.New(slog.DiscardHandler))
	reg := prometheus.NewRegistry()
	reg.MustRegister(histogramsOnly{d})
	d.OrchestratorTurnStarted("sort", 3000)
	d.OrchestratorTurnStarted("decide", 9000)
	d.OrchestratorTurnEnded("decide", "built_in", "done")
	d.OrchestratorTokens(10, 4, -1)
	want := `
# HELP windkraft_orchestrator_turn_runs_started_total Runs that started for a turn of the orchestrator, by stage: sort or decide. A repeat of a failed run counts again. Per process.
# TYPE windkraft_orchestrator_turn_runs_started_total counter
windkraft_orchestrator_turn_runs_started_total{stage="decide"} 1
windkraft_orchestrator_turn_runs_started_total{stage="sort"} 1
# HELP windkraft_orchestrator_turn_tokens_total Tokens of the runs of turns of the orchestrator, by kind: input, output or cache_read. Per process.
# TYPE windkraft_orchestrator_turn_tokens_total counter
windkraft_orchestrator_turn_tokens_total{kind="cache_read"} 0
windkraft_orchestrator_turn_tokens_total{kind="input"} 10
windkraft_orchestrator_turn_tokens_total{kind="output"} 4
# HELP windkraft_orchestrator_turns_finished_total Turns of the orchestrator that ended, by stage, by source: built_in or external, and by end: done, failed or dropped. Per process.
# TYPE windkraft_orchestrator_turns_finished_total counter
windkraft_orchestrator_turns_finished_total{end="done",source="built_in",stage="decide"} 1
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want), "windkraft_orchestrator_turn_runs_started_total",
		"windkraft_orchestrator_turn_tokens_total", "windkraft_orchestrator_turns_finished_total"); err != nil {
		t.Error(err)
	}
}

func TestOldestWaitLeavesOutPausedTasksAndCountsFromTheResume(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	runner := f.runner(false)
	task := f.task("active", "waiting", "", 2*time.Hour)
	f.exec(`UPDATE tasks SET runner_id = $1 WHERE id = $2`, runner, task)
	reg := gather(t, metrics.NewDomain(nil), f, 0)
	waiting := func() float64 {
		t.Helper()
		families, err := reg.Gather()
		if err != nil {
			t.Fatal(err)
		}
		for _, mf := range families {
			if mf.GetName() != "windkraft_oldest_waiting_task_age_seconds" {
				continue
			}
			for _, m := range mf.GetMetric() {
				if m.GetLabel()[0].GetValue() == "waiting" {
					return m.GetGauge().GetValue()
				}
			}
		}
		return -1
	}
	if a := waiting(); a != 0 {
		t.Errorf("age while only a paused task waits = %v, want 0", a)
	}
	f.exec(`UPDATE runners SET enabled = true, resumed_at = now() - interval '5 minutes' WHERE id = $1`, runner)
	if a := waiting(); a < 300 || a > 360 {
		t.Errorf("age after the resume = %v, want about 300", a)
	}
}

func TestReworkRoundsHaveFiveSeriesFromTheStart(t *testing.T) {
	t.Parallel()
	d := metrics.NewDomain(slog.New(slog.DiscardHandler))
	want := func(finding, other int) string {
		return fmt.Sprintf(`
# HELP windkraft_rework_rounds_total Results that sent a task back to an earlier step, by reason: finding, red_check, conflict, other or not_recorded. Per process.
# TYPE windkraft_rework_rounds_total counter
windkraft_rework_rounds_total{reason="conflict"} 0
windkraft_rework_rounds_total{reason="finding"} %d
windkraft_rework_rounds_total{reason="not_recorded"} 0
windkraft_rework_rounds_total{reason="other"} %d
windkraft_rework_rounds_total{reason="red_check"} 0
`, finding, other)
	}
	compare := func(expected string) {
		t.Helper()
		if err := testutil.CollectAndCompare(histogramsOnly{d}, strings.NewReader(expected), "windkraft_rework_rounds_total"); err != nil {
			t.Error(err)
		}
	}
	compare(want(0, 0))
	d.TaskReturned("finding")
	// A reason the list lacks makes no series of its own.
	d.TaskReturned("0199c0de-0000-7000-8000-000000000000")
	compare(want(1, 1))
}

func TestBriefMetrics(t *testing.T) {
	t.Parallel()
	d := metrics.NewDomain(nil)
	reg := prometheus.NewRegistry()
	reg.MustRegister(histogramsOnly{d})
	d.BriefBuilt(31000, []brief.Overrun{{Section: "people"}, {Section: "unknown"}})
	fs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var histogram, counter bool
	for _, f := range fs {
		switch f.GetName() {
		case "windkraft_brief_bytes":
			h := f.Metric[0].Histogram
			for _, b := range h.Bucket {
				if b.GetUpperBound() == 31000 {
					histogram = h.GetSampleCount() == 1 && b.GetCumulativeCount() == 1
				}
			}
		case "windkraft_brief_budget_overruns_total":
			for _, m := range f.Metric {
				if m.Label[0].GetValue() == "people" {
					counter = len(f.Metric) == 7 && m.Counter.GetValue() == 1
				}
			}
		}
	}
	if !counter || !histogram {
		t.Fatalf("counter %v, histogram %v", counter, histogram)
	}
}
