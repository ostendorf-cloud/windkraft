// SPDX-License-Identifier: Elastic-2.0

package activity_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatalf("seed %q: %v", sql, err)
	}
}

func (w *world) report(from, to time.Time) gen.OrchestratorActivity {
	w.t.Helper()
	res, err := w.handlers(to).GetOrchestratorActivity(w.t.Context(), gen.GetOrchestratorActivityRequestObject{
		Params: gen.GetOrchestratorActivityParams{From: from, To: to},
	})
	if err != nil {
		w.t.Fatalf("GetOrchestratorActivity: %v", err)
	}
	return gen.OrchestratorActivity(res.(gen.GetOrchestratorActivity200JSONResponse))
}

func (w *world) passTask() uuid.UUID {
	w.t.Helper()
	return w.insert(`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'Pass it', 'new', 'agent') RETURNING id`, w.project)
}

type logEntry struct {
	key       gen.OrchestratorKey
	operation string
	state     gen.OrchestratorEntryState
	// at is when it was created, answered when a person decided, both in minutes.
	at, answered int
	task         *uuid.UUID
}

func (w *world) entry(e logEntry) {
	w.t.Helper()
	var answered *time.Time
	if e.answered != 0 {
		v := at(e.answered)
		answered = &v
	}
	w.exec(`INSERT INTO orchestrator_log (source, key, operation, task_id, request, dedupe, reason, state, created_at, answered_at)
		VALUES ('external', $1, $2, $3, '{}', sha256(convert_to(gen_random_uuid()::text, 'UTF8')), 'why', $4, $5, $6)`,
		e.key, e.operation, e.task, e.state, at(e.at), answered)
}

// passedOn is a task the orchestrator passed on: the entry and the stay it
// opened. An until of 0 leaves the stay open.
func (w *world) passedOn(from, until int) uuid.UUID {
	w.t.Helper()
	task := w.passTask()
	w.entry(logEntry{key: gen.KeyPassOn, operation: "passOnTask", state: gen.EntryDone, at: from, task: &task})
	w.personStay(task, from, until)
	return task
}

func (w *world) personStay(task uuid.UUID, from, until int) {
	w.t.Helper()
	var ended *time.Time
	if until != 0 {
		v := at(until)
		ended = &v
	}
	w.exec(`INSERT INTO task_stays (task_id, state, audience, started_at, ended_at) VALUES ($1, 'needs_attention', 'person', $2, $3)`,
		task, at(from), ended)
}

func (w *world) question(state string, from, until int) uuid.UUID {
	w.t.Helper()
	message := w.insert(`INSERT INTO orchestrator_messages (author, body) VALUES ('orchestrator', 'Well?') RETURNING id`)
	return w.insert(`INSERT INTO orchestrator_questions (message_id, kind, title, body, state, created_at, updated_at)
		VALUES ($1, 'question', 'Well?', '', $2, $3, $4) RETURNING id`, message, state, at(from), at(until))
}

func (w *world) turn(source, stage string, created int) uuid.UUID {
	w.t.Helper()
	return w.insert(`INSERT INTO orchestrator_turns (source, stage, state, wait_id, created_at)
		VALUES ($1::text, $2, 'done', CASE WHEN $1::text = 'external' THEN uuidv7() END, $3) RETURNING id`, source, stage, at(created))
}

// turnRuns adds runs to a turn, each with its cost in millionths of a dollar. A
// cost below 0 is a run that reported no usage.
func (w *world) turnRuns(turn uuid.UUID, costs ...int64) {
	w.t.Helper()
	runner := w.insert(`INSERT INTO runners (name, enabled, token_hash) VALUES ($1::text, true, sha256(convert_to($1::text, 'UTF8'))) RETURNING id`, turn.String())
	session := w.insert(`INSERT INTO sessions (orchestrator_turn_id, step_key, step_name, runner_id, account, agent_type, model, ended)
		VALUES ($1, 'orchestrator', 'Orchestrator', $2, 'a', 'claude', '', true) RETURNING id`, turn, runner)
	for i, cost := range costs {
		id := w.insert(`INSERT INTO runs (session_id, attempt, state, created_at, ended_at) VALUES ($1, $2, 'succeeded', $3, $4) RETURNING id`,
			session, i+1, at(20), at(3000))
		if cost >= 0 {
			w.exec(`UPDATE runs SET usage_requests = 1, usage_costed_requests = 1, usage_input_tokens = 100, usage_output_tokens = 10,
				usage_cache_read_tokens = 1000, usage_cache_creation_tokens = 5, usage_cost_micros = $2 WHERE id = $1`, id, cost)
		}
	}
}

func durations(count int64, median, slowest float64) gen.ActivityDurations {
	return gen.ActivityDurations{Count: count, MedianSeconds: &median, SlowestTenthSeconds: &slowest}
}

func TestOrchestratorReport(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const end = 1440
	w.exec(`INSERT INTO orchestrator_authority (key, mode) VALUES ('tasks', 'ask')`)

	// Turns: at from and before to count, at to and before from do not.
	w.turnRuns(w.turn("built_in", "sort", 0), 1_500_000, -1, 500_000)
	w.turnRuns(w.turn("built_in", "decide", 10), -1)
	w.turn("external", "decide", end-1)
	w.turnRuns(w.turn("built_in", "sort", end), 1)
	w.turn("built_in", "decide", -1)

	w.entry(logEntry{key: gen.KeyTasks, operation: "createTask", state: gen.EntryDone, at: 0})
	w.entry(logEntry{key: gen.KeyTasks, operation: "updateTask", state: gen.EntryTakenBack, at: 5})
	w.entry(logEntry{key: gen.KeyTasks, operation: "updateTask", state: gen.EntryDone, at: end})
	w.entry(logEntry{key: gen.KeyTasks, operation: "updateTask", state: gen.EntryDone, at: -1})
	w.entry(logEntry{key: gen.KeyPlan, operation: "respondToTask", state: gen.EntryDone, at: 10, answered: 20})
	w.entry(logEntry{key: gen.KeyPlan, operation: "respondToTask", state: gen.EntryDeclined, at: 30, answered: 60})
	w.entry(logEntry{key: gen.KeyAnswers, operation: "respondToTask", state: gen.EntryTakenBack, at: 40, answered: 42})
	// Decided outside the range.
	w.entry(logEntry{key: gen.KeyAnswers, operation: "respondToTask", state: gen.EntryDeclined, at: -60, answered: -1})
	w.entry(logEntry{key: gen.KeyHold, operation: "holdTask", state: gen.EntryDeclined, at: end - 1, answered: end})
	w.entry(logEntry{key: gen.KeyRuns, operation: "stopRun", state: gen.EntryRefused, at: 50})
	w.entry(logEntry{key: gen.KeyRuns, operation: "stopRun", state: gen.EntryFailed, at: 50})
	w.entry(logEntry{key: gen.KeyRuns, operation: "stopRun", state: gen.EntryProposed, at: 50})
	w.entry(logEntry{key: gen.KeyPassOn, operation: "setTaskLevel", state: gen.EntryDone, at: 55})

	w.question("answered", 100, 105)
	w.question("closed", 100, 101)
	w.question("open", 100, 102)
	w.question("answered", -10, -1)

	w.passedOn(200, 260)
	w.passedOn(210, 0)
	// The retention deleted the stay of this entry, and a later one exists.
	gone := w.passTask()
	w.entry(logEntry{key: gen.KeyPassOn, operation: "passOnTask", state: gen.EntryDone, at: 220, task: &gone})
	w.personStay(gone, 230, 500)
	// A picked option of a question answered this one: one case.
	picked := w.passedOn(300, 307)
	question := w.question("answered", 301, 307)
	w.exec(`INSERT INTO orchestrator_question_effects (question_id, option_index, task_id, request_id, response, state, updated_at)
		VALUES ($1, 0, $2, uuidv7(), '{}', 'applied', $3)`, question, picked, at(307))

	got := w.report(at(0), at(end))

	n := func(v int64) *int64 { return &v }
	cost := 2.0
	turns := []gen.OrchestratorActivityTurns{
		{
			Source: gen.TurnBuiltIn, Stage: gen.StageSort, Turns: 1, Runs: 3, RunsWithUsage: 2,
			InputTokens: n(200), OutputTokens: n(20), CacheReadTokens: n(2000), CacheCreationTokens: n(10), CostUsd: &cost,
		},
		{Source: gen.TurnBuiltIn, Stage: gen.StageDecide, Turns: 1, Runs: 1},
		{Source: gen.TurnExternal, Stage: gen.StageDecide, Turns: 1},
	}
	if diff := cmp.Diff(turns, got.Turns); diff != "" {
		t.Errorf("turns (-want +got):\n%s", diff)
	}

	want := map[gen.OrchestratorKey]gen.OrchestratorActivityDecisions{
		gen.KeyTasks:   {Alone: 2, TakenBack: 1},
		gen.KeyPlan:    {Accepted: 1, Declined: 1},
		gen.KeyAnswers: {Accepted: 1, TakenBack: 1},
		gen.KeyHold:    {Declined: 1},
		gen.KeyPassOn:  {Alone: 1, PassedOn: 4},
	}
	if len(got.Decisions) != 16 || got.Decisions[0].Key != gen.KeyTasks || got.Decisions[0].Mode != gen.AuthorityAsk {
		t.Fatalf("decisions = %+v", got.Decisions)
	}
	for _, d := range got.Decisions {
		expected := want[d.Key]
		expected.Key, expected.Mode = d.Key, d.Mode
		if diff := cmp.Diff(expected, d); diff != "" {
			t.Errorf("decisions of %s (-want +got):\n%s", d.Key, diff)
		}
	}

	answers := gen.OrchestratorActivityAnswers{
		// 2, 5, 6, 10, 30 and 60 minutes.
		Total:     durations(6, 480, 3600),
		Proposals: durations(3, 600, 1800),
		Questions: durations(2, 330, 360),
		PassedOn:  durations(1, 3600, 3600),
	}
	if diff := cmp.Diff(answers, got.Answers); diff != "" {
		t.Errorf("answers (-want +got):\n%s", diff)
	}
}

func TestOrchestratorReportOfNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	got := w.report(at(0), at(60))
	turns := []gen.OrchestratorActivityTurns{
		{Source: gen.TurnBuiltIn, Stage: gen.StageSort},
		{Source: gen.TurnBuiltIn, Stage: gen.StageDecide},
		{Source: gen.TurnExternal, Stage: gen.StageDecide},
	}
	if diff := cmp.Diff(turns, got.Turns); diff != "" {
		t.Errorf("turns (-want +got):\n%s", diff)
	}
	if len(got.Decisions) != 16 {
		t.Fatalf("decisions = %+v", got.Decisions)
	}
	for _, d := range got.Decisions {
		if d.Alone+d.Accepted+d.PassedOn+d.Declined+d.TakenBack != 0 {
			t.Errorf("decisions = %+v", d)
		}
	}
	if diff := cmp.Diff(gen.OrchestratorActivityAnswers{}, got.Answers); diff != "" {
		t.Errorf("answers (-want +got):\n%s", diff)
	}
}

func TestOrchestratorReportRange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for name, to := range map[string]time.Time{"empty": at(0), "too long": at(0).AddDate(2, 0, 0)} {
		_, err := w.handlers(at(60)).GetOrchestratorActivity(t.Context(), gen.GetOrchestratorActivityRequestObject{
			Params: gen.GetOrchestratorActivityParams{From: at(0), To: to},
		})
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
