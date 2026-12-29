// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// finishRun reports the end of a run with a result file.
func (e *schedEnv) finishRun(run uuid.UUID, result string) {
	e.t.Helper()
	zero := 0
	if err := e.run(engine.RunFinished{ExitCode: &zero, Result: &result}, run); err != nil {
		e.t.Fatalf("RunFinished: %v", err)
	}
}

func okResult(outcome string) string {
	return `{"outcome":"` + outcome + `","comment":"Done."}`
}

func TestSchedulerStartsRunsInTheOrderOfTheContract(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "personal", 3, true)

	low := e.taskOfPriority(project.Id, "low and oldest", "low")
	younger := e.taskOfPriority(project.Id, "normal younger", "normal")
	c := e.taskOfPriority(project.Id, "normal that ran before", "normal")
	urgent := e.taskOfPriority(project.Id, "urgent", "urgent")
	b := e.taskOfPriority(project.Id, "normal new", "normal")
	for _, task := range []gen.Task{low, b, c, urgent, younger} {
		e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	}
	e.oldestFirst(low, b, c, urgent, younger)
	// Task c ran before: it has a session already.
	e.exec(`WITH s AS (
			INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
			SELECT $1, 'build', 'Build', id, 'personal', 'claude', '' FROM runners LIMIT 1 RETURNING id)
		INSERT INTO runs (session_id, attempt, state, started_at, ended_at) SELECT id, 1, 'succeeded', now(), now() FROM s`, c.Id)

	e.tick()
	// Three slots: the urgent task, the one that ran before, the oldest normal one.
	if got := e.hub.started(); !slices.Equal(got, []int64{int64(urgent.Number), int64(c.Number), int64(b.Number)}) {
		t.Errorf("started = %v, want urgent #%d, ran before #%d, normal #%d", got, urgent.Number, c.Number, b.Number)
	}
	if st, status := e.state(low.Id); st != "active" || status != "waiting" {
		t.Errorf("the task without a slot is %s/%s", st, status)
	}
	// A second tick starts nothing: every slot is taken.
	e.tick()
	if len(e.hub.started()) != 3 {
		t.Errorf("started = %v", e.hub.started())
	}

	start := e.hub.starts[0]
	if start.Resume || start.AgentType != "claude" || start.Model != "" || start.Account != "personal" || start.Cols != 200 || start.Rows != 50 ||
		start.StepKey != "build" || start.DefaultBranch != "main" || start.RepositoryURL != project.RepositoryUrl ||
		start.TimeoutSeconds != 3600 || start.Brief == "" || start.RunID == uuid.Nil || start.SessionID == uuid.Nil {
		t.Errorf("start = %+v", start)
	}
	if !e.hub.starts[1].Resume {
		t.Error("a task that ran before did not resume its session")
	}
	scheduler := decode[gen.Scheduler](t, e.do(http.MethodGet, "/scheduler", nil), http.StatusOK)
	if scheduler.AgentTypes[0].Slots != 3 || scheduler.AgentTypes[0].Running != 3 || scheduler.Waiting != 2 || scheduler.RunningTasks != 3 {
		t.Errorf("scheduler = %+v", scheduler)
	}
}

func TestRunningTasksAndTheStepStatusFilter(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	other := e.project("other", w.Id)
	task := func(projectID uuid.UUID, title, status string) uuid.UUID {
		id := e.newTask(projectID, title).Id
		e.apply(id, engine.Command{Kind: engine.CmdStart})
		e.exec("UPDATE tasks SET step_status = $2 WHERE id = $1", id, status)
		return id
	}
	running := task(project.Id, "running", "running")
	checking := task(project.Id, "checking", "checking")
	task(project.Id, "waiting", "waiting")
	task(project.Id, "with a person", "waiting_for_person")
	elsewhere := task(other.Id, "running elsewhere", "running")

	// A run that is no run of a task does not count.
	e.runnerOf("r1", "personal", 3, true)
	e.exec(`WITH m AS (
			INSERT INTO messages (body, created_by_user_id) SELECT 'idea', id FROM users LIMIT 1 RETURNING id),
		s AS (
			INSERT INTO sessions (message_id, step_key, step_name, runner_id, account, agent_type, model)
			SELECT m.id, 'sort', 'Sorting', r.id, 'personal', 'claude', '' FROM m, (SELECT id FROM runners LIMIT 1) r RETURNING id)
		INSERT INTO runs (session_id, attempt, state, started_at) SELECT id, 1, 'running', now() FROM s`)

	scheduler := decode[gen.Scheduler](t, e.do(http.MethodGet, "/scheduler", nil), http.StatusOK)
	if scheduler.RunningTasks != 3 || scheduler.Waiting != 1 {
		t.Errorf("running tasks = %d, waiting = %d, want 3 and 1", scheduler.RunningTasks, scheduler.Waiting)
	}

	list := func(query string) ([]uuid.UUID, *string) {
		out := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks?"+query, nil), http.StatusOK)
		ids := []uuid.UUID{}
		for _, it := range out.Items {
			ids = append(ids, it.Id)
		}
		return ids, out.NextCursor
	}
	filter := "step_status=running,checking"
	if got, _ := list(filter); !slices.Equal(got, []uuid.UUID{elsewhere, checking, running}) {
		t.Errorf("%s = %v", filter, got)
	}
	if got, _ := list(filter + "&project_id=" + project.Id.String()); !slices.Equal(got, []uuid.UUID{checking, running}) {
		t.Errorf("one project = %v", got)
	}
	first, cursor := list(filter + "&limit=2")
	if len(first) != 2 || cursor == nil {
		t.Fatalf("first page = %v, cursor %v", first, cursor)
	}
	if rest, _ := list(filter + "&limit=2&cursor=" + *cursor); !slices.Equal(rest, []uuid.UUID{running}) {
		t.Errorf("second page = %v", rest)
	}
	expectProblem(t, e.do(http.MethodGet, "/tasks?step_status=busy", nil), http.StatusBadRequest, gen.ValidationFailed)
}

func TestSchedulerPause(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "personal", 3, true)

	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": true}), http.StatusOK)
	task := e.newTask(project.Id, "t")
	e.tick()
	if st := e.getTask(task.Id).State; st != gen.TaskState("new") || len(e.hub.started()) != 0 {
		t.Errorf("a paused scheduler started something: %s, %v", st, e.hub.started())
	}

	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": false}), http.StatusOK)
	e.tick()
	if len(e.hub.started()) != 1 {
		t.Errorf("started = %v", e.hub.started())
	}
}

func TestSchedulerLimitPauseBlocksTheAccount(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	blocked := e.runnerOf("blocked", "paused-account", 2, true)
	free := e.runnerOf("free", "other-account", 1, true)
	e.exec("INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('paused-account', 'claude', $1)", e.clock.Now().Add(time.Hour))

	for i := range 3 {
		e.apply(e.newTask(project.Id, "t"+string(rune('a'+i))).Id, engine.Command{Kind: engine.CmdStart})
	}
	e.tick()
	if len(e.hub.starts) != 1 || e.hub.starts[0].TaskNumber == 0 {
		t.Fatalf("starts = %+v", e.hub.starts)
	}
	var bound uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE number = $1", e.hub.starts[0].TaskNumber).Scan(&bound); err != nil || bound != free {
		t.Errorf("the task is bound to %v, want the runner of the free account %v (blocked %v)", bound, free, blocked)
	}
	pauses := decode[gen.Scheduler](t, e.do(http.MethodGet, "/scheduler", nil), http.StatusOK).LimitPauses
	if len(pauses) != 1 || pauses[0].Account != "paused-account" {
		t.Errorf("pauses = %+v", pauses)
	}

	// The pause ends with the clock.
	e.clock.Advance(2 * time.Hour)
	e.tick()
	if len(e.hub.starts) != 3 {
		t.Errorf("after the pause: %d starts", len(e.hub.starts))
	}
}

func TestSchedulerBindsOnlyToAllowedRunnersAndKeepsTheBinding(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	allowed := e.runnerOf("allowed", "a", 1, true)
	stranger := e.runnerOf("stranger", "b", 5, true)
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"runner_ids": []uuid.UUID{allowed}}), http.StatusOK)

	first := e.started(project.Id)
	e.tick()
	var bound uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", first.Id).Scan(&bound); err != nil || bound != allowed {
		t.Fatalf("bound to %v, want the allowed runner (the stranger is %v)", bound, stranger)
	}
	// The one allowed runner has no free slot: the second task waits, although
	// the stranger has room.
	second := e.started(project.Id)
	e.tick()
	if st, status := e.state(second.Id); st != "active" || status != "waiting" || len(e.hub.started()) != 1 {
		t.Errorf("second task = %s/%s, starts = %v", st, status, e.hub.started())
	}

	// A task stays on its runner: when that runner goes away it waits for it.
	e.hub.disconnect(allowed)
	e.apply(first.Id, engine.Command{Kind: engine.CmdAttention, Reason: "stopped"})
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+first.Id.String()+"/retry", nil), http.StatusOK)
	e.tick()
	if st, status := e.state(first.Id); st != "active" || status != "waiting" {
		t.Errorf("the bound task = %s/%s", st, status)
	}
}

func TestStartFrameThatCannotBeSentCountsNoFailure(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)

	e.hub.failStart = engine.ErrRunnerGone
	e.tick()
	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "waiting" {
		t.Fatalf("task = %s/%s", st, status)
	}
	var failures int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM task_step_counters WHERE task_id = $1 AND failures > 0", task.Id).Scan(&failures); err != nil || failures != 0 {
		t.Errorf("failures = %d, %v", failures, err)
	}
	var lost int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM runs WHERE state = 'lost'").Scan(&lost); err != nil || lost != 2 {
		t.Errorf("lost runs = %d, %v", lost, err)
	}

	e.hub.failStart = nil
	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "running" {
		t.Errorf("after the runner came back: %s/%s", st, status)
	}
	// No earlier run ever started on the runner: the session is not resumed.
	if last := e.hub.lastStart(t); last.Resume || strings.Contains(last.Brief, "earlier session") {
		t.Errorf("the start after unsent starts resumes a session: resume=%v", last.Resume)
	}
}

func TestSchedulerGoneRunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 2, true)
	running := e.started(project.Id)
	waiting := e.started(project.Id)
	e.tick()
	e.hub.disconnect(runner)

	// Away for a short time: nothing happens.
	e.clock.Advance(10 * time.Minute)
	e.tick()
	if st, status := e.state(running.Id); st != "active" || status != "running" {
		t.Errorf("after ten minutes: %s/%s", st, status)
	}

	// Away for 15 minutes: the runs are lost without a repeat, and the tasks are taken over. No
	// step that pushes has finished, so nothing exists only on the runner.
	e.clock.Advance(6 * time.Minute)
	e.tick()
	for _, id := range []uuid.UUID{running.Id, waiting.Id} {
		got := e.getTask(id)
		if got.State != gen.TaskState("active") || got.AttentionReason != nil || stepOf(got) != "build" {
			t.Errorf("task %d = %+v", got.Number, got)
		}
		var runnerID *uuid.UUID
		var lease int64
		if err := e.pool.QueryRow(t.Context(), "SELECT runner_id, lease FROM tasks WHERE id = $1", id).Scan(&runnerID, &lease); err != nil || runnerID != nil || lease < 2 {
			t.Errorf("task %d: runner %v, lease %d, %v", got.Number, runnerID, lease, err)
		}
		if n := e.releasedNotes(id); n != 1 {
			t.Errorf("task %d: %d comments about the release", got.Number, n)
		}
	}
	var state string
	if err := e.pool.QueryRow(t.Context(), "SELECT state FROM runs ORDER BY created_at LIMIT 1").Scan(&state); err != nil || state != "lost" {
		t.Errorf("run state = %q, %v", state, err)
	}
	var failures int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM task_step_counters WHERE failures > 0").Scan(&failures); err != nil || failures != 0 {
		t.Errorf("a lost run was counted: %d, %v", failures, err)
	}
}

func TestSchedulerDisabledRunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 1, true)
	running := e.started(project.Id)
	e.tick()
	waiting := e.started(project.Id)
	e.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", runner, waiting.Id)

	body := map[string]any{"name": "r1", "enabled": false, "read_access": true, "capacity": []map[string]any{{"agent_type": "claude", "slots": 1}}}
	decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+runner.String(), body), http.StatusOK)
	e.tick()
	// A disabled runner finishes its running runs. A waiting task with no run
	// loses nothing and is released.
	if st, status := e.state(running.Id); st != "active" || status != "running" {
		t.Errorf("running task = %s/%s", st, status)
	}
	if st, status := e.state(waiting.Id); st != "active" || status != "waiting" || e.releasedNotes(waiting.Id) != 1 || e.runnerOfTask(waiting.Id) != nil {
		t.Errorf("waiting task = %s/%s, released %d times, runner %v", st, status, e.releasedNotes(waiting.Id), e.runnerOfTask(waiting.Id))
	}
}

// releasedNotes counts the runner_released comments of a task.
func (e *schedEnv) releasedNotes(task uuid.UUID) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), "SELECT count(*) FROM comments WHERE task_id = $1 AND code = $2", task, engine.CodeRunnerReleased).Scan(&n); err != nil {
		e.t.Fatalf("count comments: %v", err)
	}
	return n
}

// runnerOfTask returns the runner a task is bound to.
func (e *schedEnv) runnerOfTask(task uuid.UUID) *uuid.UUID {
	e.t.Helper()
	var id *uuid.UUID
	if err := e.pool.QueryRow(e.t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", task).Scan(&id); err != nil {
		e.t.Fatalf("read runner: %v", err)
	}
	return id
}

// boundTask starts a task that waits on its step, bound to a runner. When
// lastRun is not empty, the task has an earlier run that ended in that state.
func (e *schedEnv) boundTask(project, runner uuid.UUID, lastRun string) gen.Task {
	e.t.Helper()
	task := e.started(project)
	e.exec("UPDATE tasks SET runner_id = $1 WHERE id = $2", runner, task.Id)
	if lastRun != "" {
		e.exec(`WITH s AS (
				INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
				VALUES ($1, 'build', 'Build', $2, 'claude-sonnet', 'claude', 'sonnet') RETURNING id)
			INSERT INTO runs (session_id, attempt, state, started_at, ended_at) SELECT id, 1, $3, now(), now() FROM s`, task.Id, runner, lastRun)
	}
	return task
}

func (e *schedEnv) disableRunner(runner uuid.UUID) {
	e.t.Helper()
	body := map[string]any{"name": "r1", "enabled": false, "read_access": true, "capacity": []map[string]any{{"agent_type": "claude", "slots": 1}}}
	decode[gen.Runner](e.t, e.do(http.MethodPut, "/runners/"+runner.String(), body), http.StatusOK)
}

func TestSchedulerReleasesATaskOfAGoneRunner(t *testing.T) {
	t.Parallel()
	for name, gone := range map[string]func(e *schedEnv, runner uuid.UUID){
		"disabled": func(e *schedEnv, runner uuid.UUID) { e.disableRunner(runner) },
		"away":     func(e *schedEnv, _ uuid.UUID) { e.clock.Advance(engine.RunnerGoneAfter + time.Minute) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			first := e.runnerOf("r1", "a", 1, false)
			task := e.boundTask(project.Id, first, "succeeded")

			gone(e, first)
			second := e.runnerOf("r2", "b", 1, true)
			e.tick()
			// The pass that releases the task also places it: goneRunners runs before the placement.
			if st, status := e.state(task.Id); st != "active" || status != "running" || e.runnerOfTask(task.Id) == nil || *e.runnerOfTask(task.Id) != second {
				t.Fatalf("after the tick: %s/%s on %v, want running on %s", st, status, e.runnerOfTask(task.Id), second)
			}
			if n := e.releasedNotes(task.Id); n != 1 {
				t.Errorf("runner_released comments = %d, want 1", n)
			}
			if got := e.hub.started(); len(got) != 1 {
				t.Errorf("starts = %v, want one", got)
			}
			// A second tick changes nothing.
			e.tick()
			if n := e.releasedNotes(task.Id); n != 1 || len(e.hub.started()) != 1 {
				t.Errorf("after the second tick: %d comments, starts %v", n, e.hub.started())
			}
		})
	}
}

// A task without a finished step has nothing that exists only on its runner.
func TestSchedulerReleasesATaskWithoutAFinishedStep(t *testing.T) {
	t.Parallel()
	for _, last := range []string{"failed", "stopped", "lost"} {
		t.Run(last, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			first := e.runnerOf("r1", "a", 1, false)
			task := e.boundTask(project.Id, first, last)

			e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
			e.tick()
			if st, status := e.state(task.Id); st != "active" || status != "waiting" || e.releasedNotes(task.Id) != 1 || e.runnerOfTask(task.Id) != nil {
				t.Errorf("task = %s/%s, released %d times, runner %v", st, status, e.releasedNotes(task.Id), e.runnerOfTask(task.Id))
			}
		})
	}
}

// A paused runner keeps what it cannot hand over safely, also when its account is at a limit and
// another runner could take the task.
func TestSchedulerKeepsATaskOfAPausedRunner(t *testing.T) {
	t.Parallel()
	for _, last := range []string{"failed", "stopped", "lost"} {
		for _, limited := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, limited %v", last, limited), func(t *testing.T) {
				t.Parallel()
				e := newSchedEnv(t)
				w := e.workflow("flow", "build")
				project := e.project("shop", w.Id)
				first := e.runnerOf("r1", "a", 1, true)
				task := e.boundTask(project.Id, first, last)
				if limited {
					e.exec("INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('a', 'claude', $1)", e.clock.Now().Add(time.Hour))
				}

				e.disableRunner(first)
				e.runnerOf("r2", "b", 1, true)
				e.tick()
				e.tick()
				if st, status := e.state(task.Id); st != "active" || status != "waiting" {
					t.Fatalf("task = %s/%s", st, status)
				}
				if got := e.runnerOfTask(task.Id); got == nil || *got != first || e.releasedNotes(task.Id) != 0 || len(e.hub.started()) != 0 {
					t.Errorf("runner %v, released %d times, starts %v", got, e.releasedNotes(task.Id), e.hub.started())
				}
			})
		}
	}
}

func TestSchedulerNeverWidensReadAccessOnRelease(t *testing.T) {
	t.Parallel()
	for _, paused := range []bool{false, true} {
		t.Run(fmt.Sprintf("paused %v", paused), func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			first := e.runnerOf("r1", "a", 1, false)
			e.exec("UPDATE runners SET read_access = false WHERE id = $1", first)
			task := e.boundTask(project.Id, first, "succeeded")

			if paused {
				e.exec("UPDATE runners SET enabled = false WHERE id = $1", first)
			} else {
				e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
			}
			e.runnerOf("r2", "b", 1, true)
			e.tick()
			e.tick()
			got := e.getTask(task.Id)
			if paused {
				if st, status := e.state(task.Id); st != "active" || status != "waiting" {
					t.Fatalf("task = %s/%s", st, status)
				}
			} else if got.State != gen.TaskState("needs_attention") || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("runner_lost") {
				t.Fatalf("task = %+v", got)
			}
			if n := e.releasedNotes(task.Id); n != 0 || len(e.hub.started()) != 0 {
				t.Errorf("released %d times, starts %v", n, e.hub.started())
			}
		})
	}
}

func TestSchedulerMovesAWaitingCheck(t *testing.T) {
	t.Parallel()
	e, runner, task := pausedBeforeCheck(t)
	if st, status := e.state(task); st != "active" || status != "checking" || e.releasedNotes(task) != 0 {
		t.Fatalf("task = %s/%s", st, status)
	}
	if got := e.runnerOfTask(task); got == nil || *got != runner || len(e.hub.checks) != 0 {
		t.Fatalf("runner %v, checks sent %d", got, len(e.hub.checks))
	}
	e.resumeRunner(runner)
	e.tick()
	if len(e.hub.checks) != 1 {
		t.Errorf("checks sent after the resume = %d, want 1", len(e.hub.checks))
	}
}

// The check of a runner that stayed away moves with its task: the branch is pushed.
func TestSchedulerMovesACheckOfAGoneRunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 1, false)
	task := e.boundTask(project.Id, runner, "succeeded")
	e.exec("UPDATE tasks SET step_status = 'checking' WHERE id = $1", task.Id)

	e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
	e.tick()
	if e.releasedNotes(task.Id) != 1 || e.runnerOfTask(task.Id) != nil {
		t.Errorf("released %d times, runner %v", e.releasedNotes(task.Id), e.runnerOfTask(task.Id))
	}
}

// A finished step whose branch is not on the remote may exist only on the runner.
func TestSchedulerKeepsATaskWithUnsavedWork(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 1, false)
	task := e.boundTask(project.Id, runner, "succeeded")
	e.exec(`INSERT INTO runs (session_id, attempt, state, started_at, ended_at, created_at)
		SELECT id, 2, 'failed', now(), now(), now() + interval '1 second' FROM sessions WHERE task_id = $1 AND step_key = 'build' LIMIT 1`, task.Id)

	e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
	e.tick()
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("needs_attention") || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("runner_lost") ||
		got.AttentionDetail == nil || !strings.Contains(*got.AttentionDetail, "not on the pushed branch") || e.releasedNotes(task.Id) != 0 {
		t.Errorf("task = %+v", got)
	}
}

func TestSchedulerCountsSlotsFromTheDatabase(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "a", 1, true)
	e.started(project.Id)
	e.tick()
	second := e.started(project.Id)

	// A restart: a new service with no memory of the live run.
	restarted := engine.NewService(engine.Options{Pool: e.pool, Hub: e.hub, Now: e.clock.Now})
	if err := restarted.Tick(t.Context()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if st, status := e.state(second.Id); st != "active" || status != "waiting" || len(e.hub.started()) != 1 {
		t.Errorf("after the restart: %s/%s, starts %v", st, status, e.hub.started())
	}
}

func TestSchedulerReleasesTheQueue(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	steps := []map[string]any{
		{"key": "ready", "name": "Ready", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "next"}}},
		agentStep("build"),
	}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "q", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)

	first := e.started(project.Id)
	second := e.started(project.Id)
	if st, status := e.state(first.Id); st != "active" || status != "waiting" || stepOf(e.getTask(first.Id)) != "ready" {
		t.Fatalf("first = %s/%s", st, status)
	}

	// No runner: both wait in the queue.
	e.tick()
	if stepOf(e.getTask(first.Id)) != "ready" {
		t.Error("the task left the queue without a slot")
	}

	// One slot: one task leaves the queue and starts, the other stays.
	e.runnerOf("r1", "a", 1, true)
	e.tick()
	e.tick()
	left := 0
	for _, id := range []uuid.UUID{first.Id, second.Id} {
		if stepOf(e.getTask(id)) == "build" {
			left++
		}
	}
	if left != 1 || len(e.hub.started()) != 1 {
		t.Errorf("tasks that left the queue: %d, starts: %v", left, e.hub.started())
	}
}

func TestSchedulerSendsPendingChecksOnce(t *testing.T) {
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
	run := e.hub.lastStart(t).RunID
	e.finishRun(run, `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/7"}`)

	if st, status := e.state(task.Id); st != "active" || status != "checking" {
		t.Fatalf("task = %s/%s", st, status)
	}
	// A paused scheduler sends no check.
	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": true}), http.StatusOK)
	e.tick()
	if len(e.hub.checks) != 0 {
		t.Fatal("a paused scheduler sent a check")
	}
	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": false}), http.StatusOK)
	e.tick()
	e.tick()
	if len(e.hub.checks) != 1 {
		t.Fatalf("checks sent = %d, want 1", len(e.hub.checks))
	}
	c := e.hub.checks[0]
	if c.Action != "wait_for_ci" || c.PullRequestURL != "https://github.com/example/shop/pull/7" || c.TaskID != task.Id || c.TimeoutSeconds != 7200 || c.RepositoryURL != project.RepositoryUrl {
		t.Errorf("check = %+v", c)
	}
}

func TestStartFrameCarriesTheRepositoriesOfTheOtherProjectsForAMarkedStep(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	marked := agentStep("marked")
	marked["agent"].(map[string]any)["read_other_repositories"] = true
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{
		"name": "flow", "steps": []map[string]any{marked, agentStep("plain")},
	}), http.StatusCreated)
	project := e.project("shop", w.Id)
	e.project("billing", w.Id)
	e.project("web", w.Id)
	archived := e.project("old", w.Id)
	e.exec("UPDATE projects SET archived = true WHERE id = $1", archived.Id)
	// A second project on the repository of billing adds no second entry.
	twin := e.project("billing-twin", w.Id)
	e.exec("UPDATE projects SET repository_url = 'https://github.com/example/billing' WHERE id = $1", twin.Id)
	e.runnerOf("r1", "personal", 3, true)

	task := e.taskOfPriority(project.Id, "build it", "normal")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	e.tick()
	if len(e.hub.starts) != 1 {
		t.Fatalf("starts = %d", len(e.hub.starts))
	}
	first := e.hub.starts[0]
	var urls []string
	for _, r := range first.ReadonlyRepositories {
		urls = append(urls, r.URL)
		if r.DefaultBranch != "main" {
			t.Errorf("default branch of %s is %q", r.URL, r.DefaultBranch)
		}
	}
	want := []string{"https://github.com/example/billing", "https://github.com/example/web"}
	if !slices.Equal(urls, want) {
		t.Errorf("repositories to read = %v, want %v", urls, want)
	}
	for _, u := range append(want, "# Other repositories (read only)") {
		if !strings.Contains(first.Brief, u) {
			t.Errorf("the brief lacks %q:\n%s", u, first.Brief)
		}
	}
	if strings.Contains(first.Brief, "- "+project.RepositoryUrl) {
		t.Error("the brief lists the own repository as one to read")
	}
	if strings.Contains(first.Brief, "example/old") {
		t.Error("the brief lists an archived project")
	}

	e.finishRun(first.RunID, okResult("ok"))
	e.tick()
	if len(e.hub.starts) != 2 {
		t.Fatalf("starts = %d", len(e.hub.starts))
	}
	second := e.hub.starts[1]
	if second.StepKey != "plain" || len(second.ReadonlyRepositories) != 0 || strings.Contains(second.Brief, "Other repositories") {
		t.Errorf("the step that is not marked got repositories: %+v", second.ReadonlyRepositories)
	}
}

func TestTaskBriefLookupsWithRunAccess(t *testing.T) {
	t.Parallel()
	e, p, _ := reportsEnv(t)
	task, start := e.running(p.Id)
	h := e.withTokens()
	for path, want := range map[string]int{
		"/tasks/" + task.Id.String() + "/comments?limit=200":                             http.StatusOK,
		"/tasks?project_id=" + p.Id.String() + "&state=active,needs_attention&limit=200": http.StatusOK,
		"/tasks?project_id=" + p.Id.String() + "&state=done&limit=200":                   http.StatusOK,
		"/decisions?project_id=" + p.Id.String() + "&limit=200&q=words":                  http.StatusOK,
		"/projects?limit=200":                          http.StatusOK,
		"/tasks/" + task.Id.String() + "/rounds":       http.StatusForbidden,
		"/runs/" + start.RunID.String() + "/recording": http.StatusForbidden,
	} {
		if got := doWith(h, readToken, http.MethodGet, path, nil).Code; got != want {
			t.Errorf("%s: got %d, want %d", path, got, want)
		}
	}
}

func TestBriefFindsOlderTaskCompletedRecently(t *testing.T) {
	t.Parallel()
	e, p, _ := reportsEnv(t)
	id := e.env.doneTask(p.Id, e.clock.Now(), true)
	e.exec("UPDATE tasks SET branch = 'feat/older' WHERE id = $1", id)
	for range 200 {
		e.env.doneTask(p.Id, e.clock.Now().Add(-time.Hour), false)
	}
	_, start := e.running(p.Id)
	const pr = "https://github.com/example/shop/pull/1"
	if !strings.Contains(start.Brief, pr) {
		t.Fatal("recent completion missing from brief")
	}

	h := e.withTokens()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = host
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	client := cli.NewClient(cli.Config{Server: server.URL, Token: cli.Secret(readToken)}, "test")
	project, err := client.FindProject(t.Context(), p.Id.String())
	if err != nil {
		t.Fatal(err)
	}
	filter := cli.TaskFilter{ProjectID: &project.Id, States: []gen.TaskState{"done"}}
	items, err := client.ListTasks(t.Context(), filter, 201)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 201 || items[200].Id != id {
		t.Fatalf("expected old task last in CLI, got %d items", len(items))
	}
	detail, err := client.FindTask(t.Context(), items[200].Id.String())
	if err != nil {
		t.Fatal(err)
	}

	path := "/tasks?project_id=" + p.Id.String() + "&state=done&limit=200"
	first := decode[gen.TaskList](t, doWith(h, readToken, http.MethodGet, path, nil), http.StatusOK)
	if len(first.Items) != 200 || first.NextCursor == nil {
		t.Fatal("missing first page or cursor")
	}
	next := decode[gen.TaskList](t, doWith(h, readToken, http.MethodGet, path+"&cursor="+url.QueryEscape(*first.NextCursor), nil), http.StatusOK)
	if len(next.Items) != 1 || next.Items[0].Id != id {
		t.Fatal("old task missing from second page")
	}
	raw := decode[gen.Task](t, doWith(h, readToken, http.MethodGet, "/tasks/"+next.Items[0].Id.String(), nil), http.StatusOK)
	for name, task := range map[string]gen.Task{"CLI": detail, "GET": raw} {
		if task.Id != id || task.Branch != "feat/older" || task.PullRequestUrl == nil || *task.PullRequestUrl != pr {
			t.Errorf("%s missing task details", name)
		}
	}
}
