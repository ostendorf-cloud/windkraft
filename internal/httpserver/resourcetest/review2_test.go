// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func TestADataErrorWhileApplyingEndsTheRunAsInvalid(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	// A rule of the database the result check does not know.
	e.exec("ALTER TABLE tasks ADD CONSTRAINT no_boom CHECK (description NOT LIKE '%boom%')")

	zero := 0
	result := `{"outcome":"no_questions","comment":"ok","description":"a boom text"}`
	if err := e.run(engine.RunFinished{ExitCode: &zero, Result: &result}, start.RunID); err != nil {
		t.Fatalf("RunFinished must return nil for data the database refuses: %v", err)
	}
	var state, failure string
	if err := e.pool.QueryRow(t.Context(), "SELECT state, failure FROM runs WHERE id = $1", start.RunID).Scan(&state, &failure); err != nil || state != "failed" || failure != "invalid_result" {
		t.Errorf("run = %s %s, %v", state, failure, err)
	}
	if st, status := e.state(task.Id); st != "active" || status != "waiting" {
		t.Errorf("the first failure repeats the run: %s/%s", st, status)
	}
	// A repeated frame stays quiet.
	if err := e.run(engine.RunFinished{ExitCode: &zero, Result: &result}, start.RunID); err != nil {
		t.Errorf("repeated: %v", err)
	}
}

func TestBlockedIgnoresEveryOtherField(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	e.finishRun(start.RunID, `{"outcome":"blocked","comment":"No access.","new_tasks":"nonsense","questions":7,"pull_request_url":"not a url"}`)
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("agent_blocked") || *got.AttentionDetail != "No access." {
		t.Errorf("task = %+v", got)
	}
}

func TestAResultCountsWhateverTheExitCodeAndTheErrorSay(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	code := 143
	result := okResult("no_questions")
	if err := e.run(engine.RunFinished{ExitCode: &code, Result: &result, Error: ptr("the runner shut down")}, start.RunID); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	if got := e.getTask(task.Id); got.State != gen.TaskState("active") || stepOf(got) == "research" {
		t.Errorf("task = %+v", got)
	}
}

func TestUnknownCheckOutcomeIsAnError(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	steps := []map[string]any{
		agentStep("build"),
		{
			"key": "ci", "name": "CI", "type": "check", "check": map[string]any{"action": "wait_for_ci"},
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
	check := e.hub.checks[0].CheckID
	if err := e.checkFinished(check, "surprise", "?"); err != nil {
		t.Fatalf("CheckFinished: %v", err)
	}
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("check_error") {
		t.Errorf("task = %+v", got)
	}
}

func TestStopRunByUserNeedsALiveConnection(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	_, start := e.running(project.Id)
	e.hub.disconnect(runner)
	err := e.svc.StopRunByUser(t.Context(), start.RunID)
	if err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Errorf("StopRunByUser = %v, want invalid_state for a runner that is not connected", err)
	}
}

func TestAbsenceCountsFromTheStartOfTheServer(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, _ := e.running(project.Id)
	// The runner was last seen two hours ago, before the server was down.
	e.exec("UPDATE runners SET last_seen_at = $1 WHERE id = $2", e.clock.Now().Add(-2*time.Hour), runner)
	e.hub.disconnect(runner)

	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "running" {
		t.Fatalf("the first tick after the start lost the run: %s/%s", st, status)
	}
	e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
	e.tick()
	// No step of the task has finished, so another runner can take it from the branch.
	if got := e.getTask(task.Id); got.State != gen.TaskState("active") || got.RunnerId != nil {
		t.Errorf("task = %s, runner %v, want active and unbound", got.State, got.RunnerId)
	}
}

func TestAFinishedRunOfAMissingStepEnds(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "a", 1, true)
	task, start := e.running(project.Id)
	// The workflow loses the step while the run is alive.
	e.editRevision(w.Id, `jsonb_set(document, '{steps,0,key}', '"other"')`)
	e.finishRun(start.RunID, okResult("ok"))
	var state string
	if err := e.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", start.RunID).Scan(&state); err != nil || state != "stopped" {
		t.Errorf("run state = %q, %v", state, err)
	}
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("step_missing") {
		t.Errorf("task = %+v", got)
	}
}

func TestDeadlinesOfRunsAndChecks(t *testing.T) {
	t.Parallel()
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

	// A start the runner never confirms: lost after the timeout, as a failed run.
	if err := e.svc.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	first := e.hub.lastStart(t).RunID
	// The run was made now: the deadline counts on the clock of the database.
	e.exec("UPDATE runs SET created_at = now() - make_interval(secs => $1::int)", int32((engine.StartingTimeout+time.Minute)/time.Second))
	if err := e.svc.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := e.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", first).Scan(&state); err != nil || state != "lost" {
		t.Fatalf("run state = %q, %v", state, err)
	}
	var failures int
	if err := e.pool.QueryRow(t.Context(), "SELECT COALESCE(sum(failures), 0) FROM task_step_counters WHERE task_id = $1", task.Id).Scan(&failures); err != nil || failures != 1 {
		t.Errorf("failures = %d, %v", failures, err)
	}

	// A check nobody answers: timed out at creation plus timeout plus margin.
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/7"}`)
	e.tick()
	if len(e.hub.checks) != 1 {
		t.Fatalf("checks = %d", len(e.hub.checks))
	}
	// The deadline counts on the clock of the database: make the check older.
	e.exec("UPDATE checks SET created_at = now() - make_interval(secs => $1::int)", int32((10*time.Minute+engine.CheckMargin-time.Second)/time.Second))
	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "checking" {
		t.Fatalf("before the deadline: %s/%s: %+v", st, status, e.getTask(task.Id))
	}
	e.exec("UPDATE checks SET created_at = created_at - interval '2 seconds'")
	e.tick()
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("check_timeout") {
		t.Errorf("task = %+v", got)
	}
}

func TestLimitPausesAreCappedAndNeverShortened(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	_, start := e.running(project.Id)

	far := e.clock.Now().Add(30 * 24 * time.Hour)
	if err := e.run(engine.RunFinished{UsageLimit: true, UsageLimitUntil: &far}, start.RunID); err != nil {
		t.Fatal(err)
	}
	pausedUntil := func() time.Time {
		var at time.Time
		if err := e.pool.QueryRow(t.Context(), "SELECT paused_until FROM limit_pauses WHERE account = 'personal'").Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if got, want := pausedUntil(), e.clock.Now().Add(engine.MaxLimitPause); got.Sub(want).Abs() > time.Second {
		t.Errorf("paused until %v, want the cap %v", got, want)
	}

	// A later and shorter pause keeps the longer one. The runner of the second
	// run is paused too, so place it by hand: the pause is the account's.
	e.exec("UPDATE limit_pauses SET paused_until = $1", e.clock.Now().Add(2*time.Hour))
	e.clock.Advance(3 * time.Hour)
	e.exec("UPDATE limit_pauses SET paused_until = $1", e.clock.Now().Add(4*time.Hour))
	e.tick()
	second := e.hub.lastStart(t)
	short := e.clock.Now().Add(time.Hour)
	_ = second
	if len(e.hub.starts) != 1 {
		t.Fatalf("a run started during the pause: %d", len(e.hub.starts))
	}
	e.clock.Advance(5 * time.Hour)
	e.tick()
	if len(e.hub.starts) != 2 {
		t.Fatalf("starts = %d", len(e.hub.starts))
	}
	longer := e.clock.Now().Add(6 * time.Hour)
	e.exec("UPDATE limit_pauses SET paused_until = $1", longer)
	if err := e.run(engine.RunFinished{UsageLimit: true, UsageLimitUntil: &short}, e.hub.lastStart(t).RunID); err != nil {
		t.Fatal(err)
	}
	if got := pausedUntil(); got.Sub(longer).Abs() > time.Second {
		t.Errorf("a shorter pause shortened the longer one: %v, want %v", got, longer)
	}
}

func TestResumingTheSchedulerClearsOnlyExpiredPauses(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.exec("INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('old', 'claude', $1), ('live', 'claude', $2)",
		e.clock.Now().Add(-time.Hour), e.clock.Now().Add(time.Hour))
	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": true}), http.StatusOK)
	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": false}), http.StatusOK)
	var accounts []string
	rows, err := e.pool.Query(t.Context(), "SELECT account FROM limit_pauses ORDER BY account")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		accounts = append(accounts, a)
	}
	if len(accounts) != 1 || accounts[0] != "live" {
		t.Errorf("pauses left = %v", accounts)
	}
}

func TestAMissingProviderAccountNeedsAttention(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.do(http.MethodPost, "/provider-accounts", providerBody("claude-a", "anthropic", "subscription", 20))
	steps := []map[string]any{choiceStep("build", map[string]any{"provider": "claude", "account": "claude-a"})}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "flow", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	// Nothing in the API removes an account a step names, so the row goes directly.
	e.exec("DELETE FROM provider_accounts WHERE name = 'claude-a'")
	e.tick()
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("step_missing") ||
		got.AttentionDetail == nil || !strings.Contains(*got.AttentionDetail, "claude-a") {
		t.Errorf("task = %+v", got)
	}
}

func TestBlockedTasksDoNotHideTheRest(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	busy := e.runnerOf("busy", "a", 1, true)
	e.runnerOf("free", "b", 1, true)
	// The free runner reads more than the full one, so no task of the full one moves there.
	e.exec("UPDATE runners SET read_access = false WHERE id = $1", busy)
	// More waiting tasks than a page, all bound to a runner that is full.
	e.exec(`INSERT INTO tasks (project_id, title, state, step_key, step_status, runner_id, created_by)
	        SELECT $1, 'blocked ' || g, 'active', 'build', 'waiting', $2, 'agent' FROM generate_series(1, 650) g`, project.Id, busy)
	e.exec(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
	        SELECT id, 'build', 'Build', runner_id, 'claude-sonnet', 'claude', 'sonnet' FROM tasks LIMIT 1`)
	e.exec(`INSERT INTO runs (session_id, attempt, state, started_at) SELECT id, 1, 'running', now() FROM sessions LIMIT 1`)
	late := e.started(project.Id)
	e.tick()
	if !has(e.hub.started(), int64(late.Number)) {
		t.Errorf("the task behind %d blocked tasks was not started: %v", 650, e.hub.started())
	}
}

func TestOneTickAtATime(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "a", 1, true)
	e.started(project.Id)

	conn, err := e.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got bool
	if err := conn.QueryRow(t.Context(), "SELECT pg_try_advisory_lock($1)", int64(0x57494e44)).Scan(&got); err != nil || !got {
		t.Fatalf("lock: %v %v", got, err)
	}
	e.tick()
	if len(e.hub.starts) != 0 {
		t.Error("a tick ran while another held the lock")
	}
	if _, err := conn.Exec(t.Context(), "SELECT pg_advisory_unlock($1)", int64(0x57494e44)); err != nil {
		t.Fatal(err)
	}
	conn.Release()
	e.tick()
	if len(e.hub.starts) != 1 {
		t.Errorf("starts = %d", len(e.hub.starts))
	}
}

func TestAnUnsentStartUndoesTheBinding(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	first := e.runnerOf("first", "a", 1, true)
	task := e.started(project.Id)

	e.hub.failStart = engine.ErrRunnerGone
	e.tick()
	var bound *uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", task.Id).Scan(&bound); err != nil || bound != nil {
		t.Fatalf("binding after an unsent start = %v, %v", bound, err)
	}
	// Another runner can take the task now.
	e.hub.disconnect(first)
	second := e.runnerOf("second", "b", 1, true)
	e.hub.failStart = nil
	e.tick()
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", task.Id).Scan(&bound); err != nil || bound == nil || *bound != second {
		t.Errorf("binding = %v, want the second runner", bound)
	}
}

func TestACreatedTaskLocksTheProject(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	_, start := e.running(project.Id)

	tx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	// A foreign key can take KEY SHARE here. Only the explicit SHARE must wait.
	if _, err := tx.Exec(t.Context(), "SELECT id FROM projects WHERE id = $1 FOR NO KEY UPDATE", project.Id); err != nil {
		t.Fatal(err)
	}
	holder := tx.Conn().PgConn().PID()
	ctx := t.Context()
	done := make(chan error, 1)
	go func() {
		defer close(done)
		result := `{"outcome":"no_questions","comment":"x","new_tasks":[{"title":"More"}]}`
		zero := 0
		done <- e.svc.Reports().RunFinished(ctx, start.RunID, engine.RunFinished{Lease: start.Lease, ExitCode: &zero, Result: &result})
	}()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Logf("report at cleanup: %v", err)
		}
	})

	wait, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		err := e.pool.QueryRow(wait, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'
			AND query LIKE '-- name: GetProjectForShareTask %'
			AND $1 = ANY(pg_blocking_pids(pid))
			)`, holder).Scan(&blocked)
		if err != nil {
			t.Fatalf("waiting for GetProjectForShareTask blocked by %d: %v", holder, err)
		}
		if blocked {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("report ended before GetProjectForShareTask waited on %d: %v", holder, err)
		case <-ticker.C:
		case <-wait.Done():
			t.Fatalf("no GetProjectForShareTask wait on %d: %v", holder, wait.Err())
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("report stalled after GetProjectForShareTask was unblocked by %d", holder)
	}
	children := e.search("More", "").Items
	if len(children) != 1 || children[0].Title != "More" || children[0].ProjectId != project.Id {
		t.Fatalf("want More in project %s, got %+v", project.Id, children)
	}
}

func TestACheckDetailWithNULIsStored(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	steps := []map[string]any{
		agentStep("build"),
		{
			"key": "ci", "name": "CI", "type": "check", "check": map[string]any{"action": "wait_for_ci"},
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
	check := e.hub.checks[0].CheckID
	if err := e.checkFinished(check, "error", "gh said\x00 something"); err != nil {
		t.Fatalf("CheckFinished: %v", err)
	}
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("needs_attention") || got.AttentionDetail == nil || *got.AttentionDetail != "gh said something" {
		t.Errorf("task = %+v", got)
	}
}
