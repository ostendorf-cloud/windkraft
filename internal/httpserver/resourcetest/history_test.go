// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// stayOrder sorts the stays of one task, oldest first. After a step back of the
// clock they can start at the same time, and the open one is the last.
const stayOrder = " ORDER BY started_at, ended_at NULLS LAST, id"

// stays reads the history of a task, oldest first, each stay as
// "state/step status/reason", an open one with a star.
func (e *env) stays(task uuid.UUID) []string {
	e.t.Helper()
	return e.strings(`SELECT state || '/' || COALESCE(step_status, '') || '/' || reason || CASE WHEN ended_at IS NULL THEN '*' ELSE '' END
		FROM task_stays WHERE task_id = $1`+stayOrder, task)
}

func (e *env) strings(sql string, args ...any) []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), sql, args...)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) wantStays(task uuid.UUID, want ...string) {
	e.t.Helper()
	if got := e.stays(task); !slices.Equal(got, want) {
		e.t.Errorf("stays = %q, want %q", got, want)
	}
}

// written is the content of the history, to see that nothing was written.
func (e *env) written() []string {
	e.t.Helper()
	return e.strings(`SELECT t::text FROM task_stays t
		UNION ALL SELECT c::text FROM runner_slot_changes c ORDER BY 1`)
}

func TestStaysFollowTheStateOfATask(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "a", 1, true)

	task := e.newTask(project.Id, "t")
	e.wantStays(task.Id, "new//*")
	// A task that starts at once waits for no reason.
	e.tick()
	e.wantStays(task.Id, "new//", "active/waiting/", "active/running/*")

	e.finishRun(e.hub.lastStart(t).RunID, okResult("ok"))
	got := e.stays(task.Id)
	if open := slices.ContainsFunc(got, func(s string) bool { return s[len(s)-1] == '*' }); open || e.getTask(task.Id).State != gen.TaskState("done") {
		t.Errorf("a done task has an open stay: %q", got)
	}
}

func TestStaysOfADeferredAndActivatedTask(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	task := e.newTask(project.Id, "t")

	decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/defer", nil), http.StatusOK)
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/activate", nil), http.StatusOK)
	e.wantStays(task.Id, "new//", "backlog//", "new//*")
}

func TestStaysNameWhyATaskWaits(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)

	// No runner is connected.
	runner := e.runnerOf("r1", "a", 1, false)
	first := e.started(project.Id)
	e.tick()
	e.wantStays(first.Id, "new//", "active/waiting/no_runner*")

	// Another reason ends the stay and opens the next one.
	e.hub.connect(runner)
	e.exec("UPDATE provider_accounts SET billing = 'unknown'")
	e.tick()
	e.wantStays(first.Id, "new//", "active/waiting/no_runner", "active/waiting/billing_unknown*")

	// The same reason writes nothing.
	before := e.written()
	e.tick()
	if after := e.written(); !slices.Equal(before, after) {
		t.Errorf("a tick without a change wrote:\n%q\nbefore\n%q", after, before)
	}

	// The slot is taken by the first task.
	e.exec("UPDATE provider_accounts SET billing = 'subscription'")
	second := e.started(project.Id)
	e.oldestFirst(first, second)
	e.tick()
	if len(e.hub.started()) != 1 {
		t.Fatalf("started = %v", e.hub.started())
	}
	e.wantStays(second.Id, "new//", "active/waiting/no_slot*")

	// The pause is the reason of every waiting task.
	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": true}), http.StatusOK)
	e.tick()
	e.wantStays(second.Id, "new//", "active/waiting/no_slot", "active/waiting/scheduler_paused*")
}

// A runner without an account for the program lacks the account. The billing of no account is unknown.
func TestStaysNameNoRunnerWhenTheRunnerHasNoAccount(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 1, true)
	e.exec("UPDATE runner_capacities SET account = NULL WHERE runner_id = $1", runner)

	task := e.started(project.Id)
	e.tick()
	e.wantStays(task.Id, "new//", "active/waiting/no_runner*")
}

func TestStayOfATaskWhoseRunnerRefused(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)

	e.tickOnly()
	e.refuse(runner, e.hub.lastStart(t).RunID, "not ready")
	e.tickOnly()
	got := e.stays(task.Id)
	if last := got[len(got)-1]; last != "active/waiting/runner_refused*" {
		t.Errorf("stays = %q", got)
	}
}

func TestSlotsAreRecordedWhenTheyChange(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerOf("r1", "a", 2, true)
	slots := func() []string {
		t.Helper()
		return e.strings("SELECT slots || ' ' || enabled FROM runner_slot_changes WHERE runner_id = $1 ORDER BY changed_at, id", runner)
	}
	step := func(change string, want ...string) {
		t.Helper()
		if change != "" {
			e.clock.Advance(time.Second)
			e.exec(change)
		}
		e.tick()
		e.tick()
		if got := slots(); !slices.Equal(got, want) {
			t.Errorf("after %q: slots = %q, want %q", change, got, want)
		}
	}
	step("", "2 true")
	step("UPDATE runner_capacities SET slots = 3", "2 true", "3 true")
	step("UPDATE runners SET enabled = false", "2 true", "3 true", "3 false")
	// The pause of the scheduler does not stop the recording.
	step("UPDATE settings SET scheduler_paused = true", "2 true", "3 true", "3 false")
	step("DELETE FROM runner_capacities", "2 true", "3 true", "3 false", "0 false")
}

// The newest row is ahead of now(), as after a step back of the clock of the database.
func TestSlotsStayInOrderWhenTheClockStepsBack(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerOf("r1", "a", 2, true)
	e.tick()
	e.exec("UPDATE runner_slot_changes SET changed_at = changed_at + interval '1 minute'")
	for _, change := range []string{"UPDATE runner_capacities SET slots = 3", "UPDATE runners SET enabled = false"} {
		e.exec(change)
		e.tick()
		e.tick()
	}
	got := e.strings("SELECT slots || ' ' || enabled FROM runner_slot_changes WHERE runner_id = $1 ORDER BY changed_at, id", runner)
	if want := []string{"2 true", "3 true", "3 false"}; !slices.Equal(got, want) {
		t.Errorf("slots = %q, want %q", got, want)
	}
}

// The history holds the slots of a program, so the slots of its accounts are added up.
func TestSlotsOfSeveralAccountsAreRecordedAsOneProgram(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerWith("r1", true, capacity{"claude", "claude-a", 2})
	e.secondAccount(runner)
	for range 3 {
		e.clock.Advance(time.Second)
		e.tick()
	}
	got := e.strings("SELECT slots || ' ' || enabled FROM runner_slot_changes WHERE runner_id = $1 ORDER BY changed_at, id", runner)
	if want := []string{"3 true"}; !slices.Equal(got, want) {
		t.Errorf("slots = %q, want %q", got, want)
	}
}

func TestExpiryKeepsOpenStaysAndCurrentSlots(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "a", 2, true)
	task := e.newTask(project.Id, "t")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	e.tickOnly()
	e.clock.Advance(time.Second)
	e.exec("UPDATE runner_capacities SET slots = 3")
	e.tickOnly()
	e.exec(`INSERT INTO provider_limit_readings (account_id, "window", left_percent, first_observed_at, last_observed_at)
		SELECT id, 'week', 50, now() - interval '2 days', now() - interval '2 days' FROM provider_accounts`)

	if _, err := usagestore.New(e.pool).Expire(t.Context(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.wantStays(task.Id, "active/running/*")
	if got := e.strings("SELECT slots::text FROM runner_slot_changes WHERE runner_id = $1", runner); !slices.Equal(got, []string{"3"}) {
		t.Errorf("slots left = %q, want the current value", got)
	}
	if got := e.strings("SELECT id::text FROM provider_limit_readings"); len(got) != 0 {
		t.Errorf("old readings stayed: %q", got)
	}
}

// With no slot free the tick reads one page of the waiting list. The tasks behind
// it must not keep the pause as their reason once it is over.
func TestStaysDoNotKeepAPauseThatIsOver(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	// More waiting tasks than one page holds, and no slot at all.
	e.runnerOf("r1", "a", 1, true)
	e.exec("UPDATE runner_capacities SET slots = 0")
	e.exec(`INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by)
		SELECT $1, 'task ' || n, 'active', 'build', 'waiting', 'agent' FROM generate_series(1, 520) AS n`, project.Id)
	e.exec(`INSERT INTO task_stays (task_id, state, step_key, step_status, started_at)
		SELECT id, state, step_key, step_status, now() FROM tasks`)
	reasons := func() []string {
		t.Helper()
		return e.strings(`SELECT reason || ' ' || count(*) FROM task_stays WHERE ended_at IS NULL GROUP BY reason ORDER BY reason`)
	}

	e.exec("UPDATE settings SET scheduler_paused = true")
	e.tick()
	if got := reasons(); !slices.Equal(got, []string{"scheduler_paused 520"}) {
		t.Fatalf("paused: reasons = %q", got)
	}
	// A paused tick with nothing new writes nothing.
	before := e.written()
	e.tick()
	if !slices.Equal(before, e.written()) {
		t.Error("a second tick of the pause wrote to the history")
	}

	e.exec("UPDATE settings SET scheduler_paused = false")
	e.tick()
	if got := reasons(); !slices.Equal(got, []string{" 20", "no_slot 500"}) {
		t.Errorf("resumed: reasons = %q, want the page with its reason and the rest without one", got)
	}
}

// A transaction that started first can get a task second. Its stay must not end
// before it began.
func TestAStayNeverEndsBeforeItBegan(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	task := e.newTask(project.Id, "t")
	e.exec("UPDATE task_stays SET started_at = now() + interval '1 hour'")

	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	got := e.strings(`SELECT (a.ended_at >= a.started_at AND b.started_at = a.ended_at)::text
		FROM task_stays a JOIN task_stays b ON b.task_id = a.task_id AND b.ended_at IS NULL
		WHERE a.ended_at IS NOT NULL`)
	if !slices.Equal(got, []string{"true"}) {
		t.Errorf("the ended stay runs backwards or leaves a gap: %q", got)
	}
}

// The open stay has the lower id and the start of the ended one, as after a step
// back of the clock.
func TestStaysReadTheOpenStayLastWhenTheClockStepsBack(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	task := e.newTask(project.Id, "t")
	e.exec("DELETE FROM task_stays")
	e.exec(`INSERT INTO task_stays (id, task_id, state, step_key, step_status, audience, started_at, ended_at)
		VALUES ('00000000-0000-7000-8000-000000000001', $1, 'active', 'build', 'waiting_for_person', 'person', now(), NULL),
		       ('00000000-0000-7000-8000-000000000002', $1, 'active', 'build', 'waiting_for_person', 'orchestrator', now(), now())`, task.Id)

	e.wantStays(task.Id, "active/waiting_for_person/", "active/waiting_for_person/*")
	if got, want := e.audiences(task.Id), []string{"build orchestrator", "build person*"}; !slices.Equal(got, want) {
		t.Errorf("audiences = %q, want %q", got, want)
	}
}

// audiences reads who had to act in the stays of a task, oldest first.
func (e *env) audiences(task uuid.UUID) []string {
	e.t.Helper()
	return e.strings(`SELECT step_key || ' ' || audience || CASE WHEN ended_at IS NULL THEN '*' ELSE '' END
		FROM task_stays WHERE task_id = $1 AND (step_status = 'waiting_for_person' OR state = 'needs_attention')`+stayOrder, task)
}

func TestStaysNameWhoAPersonStepWaitsFor(t *testing.T) {
	t.Parallel()
	w := newWalker(t, true)
	w.e.orchestratorToken()
	w.agentStep("triage", okResult("judged"))
	w.at("triage_approval", "waiting_for_person")
	want := []string{"triage_approval orchestrator*"}
	if got := w.e.audiences(w.task); !slices.Equal(got, want) {
		t.Errorf("stays of the orchestrator = %q, want %q", got, want)
	}

	// Passed to a person, the wait of the person begins.
	decode[gen.Task](t, w.e.do(http.MethodPost, "/tasks/"+w.task.String()+"/pass-on", map[string]any{"reason": "Yours."}), http.StatusOK)
	want = []string{"triage_approval orchestrator", "triage_approval person*"}
	if got := w.e.audiences(w.task); !slices.Equal(got, want) {
		t.Errorf("stays after passing on = %q, want %q", got, want)
	}
}

func TestStaysNameThePersonAtAPlanApproval(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	w.settle()
	w.agentStep("research", `{"outcome":"no_questions","comment":"Clear."}`)
	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan"}`)
	w.at("plan_approval", "waiting_for_person")
	got := w.e.audiences(w.task)
	if len(got) != 1 || got[0] != "plan_approval person*" {
		t.Errorf("stays = %q", got)
	}
}
