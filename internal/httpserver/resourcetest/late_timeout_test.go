// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// overdueCheck brings a task to a check whose deadline has passed.
func overdueCheck(t *testing.T) (*schedEnv, gen.Task, uuid.UUID) {
	t.Helper()
	e := newSchedEnv(t)
	steps := []map[string]any{
		agentStep("build"),
		{
			"key": "ci", "name": "CI", "type": "check", "check": map[string]any{"action": "wait_for_ci", "timeout_seconds": 600},
			"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "build"}},
		},
	}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "c", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/7"}`)
	e.tick()
	if len(e.hub.checks) != 1 {
		t.Fatalf("checks = %d", len(e.hub.checks))
	}
	e.exec("UPDATE checks SET created_at = now() - make_interval(secs => $1::int)", int32((10*time.Minute+engine.CheckMargin+time.Minute)/time.Second))
	return e, task, e.hub.checks[0].CheckID
}

// ownConn is a connection beside the pool of the server. The pool is as small as
// four connections, and the calls that wait for a lock keep theirs.
func (e *schedEnv) ownConn() *pgx.Conn {
	e.t.Helper()
	conn, err := pgx.ConnectConfig(e.t.Context(), e.pool.Config().ConnConfig)
	if err != nil {
		e.t.Fatal(err)
	}
	// Closing releases the locks, also after a failed test.
	e.t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(e.t.Context())) })
	return conn
}

// holdTask locks the row of a task until the transaction ends.
func (e *schedEnv) holdTask(task uuid.UUID) pgx.Tx {
	e.t.Helper()
	tx, err := e.ownConn().Begin(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := tx.Exec(e.t.Context(), "SELECT 1 FROM tasks WHERE id = $1 FOR UPDATE", task); err != nil {
		e.t.Fatal(err)
	}
	return tx
}

// waitForLocks returns when this many connections wait for a lock.
func (e *schedEnv) waitForLocks(want int) {
	e.t.Helper()
	conn := e.ownConn()
	ctx, cancel := context.WithTimeout(e.t.Context(), 10*time.Second)
	defer cancel()
	for waiting := 0; waiting < want; time.Sleep(10 * time.Millisecond) {
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting); err != nil {
			e.t.Fatalf("%d of %d connections wait for a lock: %v", waiting, want, err)
		}
	}
}

func TestALateTimeoutKeepsTheResultOfACheck(t *testing.T) {
	t.Parallel()
	e, task, check := overdueCheck(t)
	tx := e.holdTask(task.Id)
	// The answer of the runner waits first, the timeout of the server behind it.
	answered, ticked := make(chan error, 1), make(chan error, 1)
	lease := e.leaseOfCheck(check)
	go func() {
		answered <- e.svc.Reports().CheckFinished(t.Context(), check, lease, "failed", "lint is red", false, nil)
	}()
	e.waitForLocks(1)
	go func() { ticked <- e.svc.Tick(t.Context()) }()
	e.waitForLocks(2)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-answered; err != nil {
		t.Fatal(err)
	}
	if err := <-ticked; err != nil {
		t.Fatal(err)
	}
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("active") || got.StepKey == nil || *got.StepKey != "build" {
		t.Errorf("task = %s, step %v, reason %v, want active at build", got.State, got.StepKey, got.AttentionReason)
	}
}

func TestALateTimeoutLeavesACheckThatGotMoreTime(t *testing.T) {
	t.Parallel()
	e, task, check := overdueCheck(t)
	tx := e.holdTask(task.Id)
	ticked := make(chan error, 1)
	go func() { ticked <- e.svc.Tick(t.Context()) }()
	e.waitForLocks(1)
	// What a heartbeat stores for a check that waited for the limit of GitHub.
	e.exec("UPDATE checks SET limit_waited_seconds = 3600 WHERE id = $1", check)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-ticked; err != nil {
		t.Fatal(err)
	}
	if st, status := e.state(task.Id); st != "active" || status != "checking" {
		t.Errorf("task = %s/%s, want active/checking", st, status)
	}
}

func TestALateLossKeepsARunThatStarted(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	if err := e.svc.LoseRun(t.Context(), start.RunID, "The runner did not start the run in time.", engine.LossNotStarted); err != nil {
		t.Fatal(err)
	}
	if st, status := e.state(task.Id); st != "active" || status != "running" {
		t.Errorf("task = %s/%s, want active/running", st, status)
	}
	if n := e.count("SELECT count(*) FROM runs WHERE state = 'running'"); n != 1 {
		t.Errorf("%d running runs, want 1", n)
	}
}

func TestALateLossKeepsTheRunOfARunnerThatIsBack(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)
	e.hub.disconnect(runner)
	e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
	// The hello arrives after the tick has read the runners.
	e.hub.onConnected = func() {
		e.exec("UPDATE runners SET last_seen_at = $1 WHERE id = $2", e.clock.Now(), runner)
	}
	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "running" {
		t.Errorf("task = %s/%s, want active/running", st, status)
	}
	if n := e.count("SELECT count(*) FROM runs WHERE id = $1 AND state = 'running'", start.RunID); n != 1 {
		t.Error("the run was lost")
	}
}

func TestALateTimeoutLeavesAnUnsentCheckOfARunnerOutsideItsHours(t *testing.T) {
	t.Parallel()
	e, task, check := overdueCheck(t)
	var runner uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM checks WHERE id = $1", check).Scan(&runner); err != nil {
		t.Fatal(err)
	}
	// Not sent, and the runner is away, so the tick does not send it.
	e.hub.disconnect(runner)
	e.exec("UPDATE checks SET sent_at = NULL WHERE id = $1", check)
	tx := e.holdTask(task.Id)
	ticked := make(chan error, 1)
	go func() { ticked <- e.svc.Tick(t.Context()) }()
	e.waitForLocks(1)
	// The hours of the runner end after the check was listed.
	e.exec("UPDATE runners SET outside_hours_until = now() + interval '1 hour' WHERE id = $1", runner)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-ticked; err != nil {
		t.Fatal(err)
	}
	if st, status := e.state(task.Id); st != "active" || status != "checking" {
		t.Errorf("task = %s/%s, want active/checking", st, status)
	}
}
