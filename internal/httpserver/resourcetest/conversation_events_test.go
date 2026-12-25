// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// The wall clock can step back: what is new and what is newer must not depend
// on a stored time.
func TestNewInputReachesTheBriefAfterTheClockSteppedBack(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	_, start := e.decide("The first wish.")
	bad := e.create("No project")
	bad["body"] = map[string]any{"project_id": uuid.New(), "title": "No project"}
	first := done(map[string]any{"message": map[string]any{"body": "The first answer."}, "actions": []any{bad}})
	first["notes"] = notes("The first note.")
	e.finish(start, first)

	// Everything stored so far carries a time of the future.
	for _, table := range []string{"orchestrator_messages", "orchestrator_turns", "orchestrator_events", "orchestrator_turn_actions"} {
		e.exec("UPDATE " + table + " SET created_at = created_at + interval '1 hour', updated_at = updated_at + interval '1 hour'")
	}
	m, next := e.decide("The second wish.")
	for _, want := range []string{"The second wish.", m.Id.String(), "The first note.", "The first answer.", "was failed"} {
		if !strings.Contains(next.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, next.Brief)
		}
	}
	list := e.conversation()
	if list[0].Id != m.Id {
		t.Errorf("the newest message is not first: %+v", list)
	}
	e.finish(next, done(nil))
	_, third := e.decide("The third wish.")
	// The refusal was shown once, to the turn after it.
	if strings.Contains(third.Brief, "was failed") {
		t.Errorf("an old refusal is shown again:\n%s", third.Brief)
	}
}

func (e *conversationEnv) events(where string) int {
	e.t.Helper()
	return e.countRows("SELECT count(*) FROM orchestrator_events WHERE " + where)
}

func (e *conversationEnv) cancel(id uuid.UUID) {
	e.t.Helper()
	decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+id.String()+"/cancel", map[string]any{}), http.StatusOK)
}

func TestWhatAPersonDoesWakesATurnAfterAMinute(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	one := e.taskOfPriority(e.project.Id, "One", "normal")
	two := e.taskOfPriority(e.project.Id, "Two", "normal")
	e.cancel(one.Id)
	e.cancel(two.Id)
	if n := e.events("kind = 'task_canceled' AND state = 'open'"); n != 2 {
		t.Fatalf("%d open events, want one per task", n)
	}
	e.noTurn()
	e.clock.Advance(61 * time.Second)
	start := e.turn()
	for _, want := range []string{fmt.Sprintf("#%d", one.Number), fmt.Sprintf("#%d", two.Number)} {
		if !strings.Contains(start.Brief, want) {
			t.Errorf("the brief lacks %s:\n%s", want, start.Brief)
		}
	}
	// What happens during a turn waits for the next one.
	three := e.taskOfPriority(e.project.Id, "Three", "normal")
	e.cancel(three.Id)
	e.clock.Advance(61 * time.Second)
	e.noTurn()
	e.finish(start, done(nil))
	e.tick()
	all := e.starts()
	if want := fmt.Sprintf("#%d", three.Number); len(all) != 2 || !strings.Contains(all[1].Brief, want) {
		t.Errorf("%d runs of turns, want a second one that names %s", len(all), want)
	}
}

func TestAnOrchestratorThatIsOffWritesNoEvents(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	e.mode("off")
	task := e.taskOfPriority(e.project.Id, "One", "normal")
	e.cancel(task.Id)
	e.tick()
	if n := e.events("true"); n != 0 {
		t.Errorf("%d events", n)
	}
}

func TestASlowRunNeedsTenRunsToCompare(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	task := e.taskOfPriority(e.project.Id, "Slow", "normal")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	e.tick()
	run := e.hub.lastStart(t).RunID
	e.exec("UPDATE runs SET started_at = $1 WHERE id = $2", e.clock.Now().Add(-40*time.Minute), run)
	// Runs of the same step that took a minute.
	ended := func(n int) {
		e.exec(`INSERT INTO runs (session_id, attempt, state, workflow_id, started_at, ended_at)
			SELECT session_id, $2, 'succeeded', workflow_id, now() - interval '1 minute', now() FROM runs WHERE id = $1`, run, n)
	}
	for n := range 9 {
		ended(100 + n)
	}
	check := func() int {
		e.clock.Advance(61 * time.Second)
		e.exec("UPDATE runners SET last_seen_at = $1", e.clock.Now())
		e.tick()
		return e.events("kind = 'run_slow'")
	}
	if n := check(); n != 0 {
		t.Fatalf("%d events with 9 runs to compare", n)
	}
	ended(200)
	if n := check(); n != 1 {
		t.Fatalf("%d events with 10 runs to compare, want 1", n)
	}
	if n := check(); n != 1 {
		t.Fatalf("%d events for one slow run", n)
	}
}

func TestAReleaseThatIsDoneWakesOnce(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	one := e.taskOfPriority(e.project.Id, "One", "normal")
	two := e.taskOfPriority(e.project.Id, "Two", "normal")
	e.exec("UPDATE tasks SET target_release = '1.0.0'")
	finish := func(id uuid.UUID) {
		e.exec("UPDATE tasks SET state = 'done', step_key = NULL, step_status = NULL, state_changed_at = now() WHERE id = $1", id)
		e.clock.Advance(61 * time.Second)
		e.tick()
	}
	finish(one.Id)
	if n := e.events("kind = 'release_done'"); n != 0 {
		t.Fatalf("%d events with a task open", n)
	}
	finish(two.Id)
	e.clock.Advance(61 * time.Second)
	e.tick()
	if n := e.events("kind = 'release_done'"); n != 1 {
		t.Fatalf("%d events, want 1", n)
	}
}

func TestRulesStayInsideTheirLimits(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	add := func(text string, enabled bool) *gen.OrchestratorRule {
		rec := e.do(http.MethodPost, "/orchestrator/rules", map[string]any{"text": text, "enabled": enabled})
		if rec.Code != http.StatusCreated {
			expectProblem(t, rec, http.StatusConflict, gen.Conflict)
			return nil
		}
		r := decode[gen.OrchestratorRule](t, rec, http.StatusCreated)
		return &r
	}
	if rec := e.do(http.MethodPost, "/orchestrator/rules", map[string]any{"text": strings.Repeat("x", 501)}); rec.Code < 400 || rec.Code >= 500 {
		t.Errorf("a rule of 501 characters: %d", rec.Code)
	}
	// 16 rules of 500 two-byte characters fill the part of the brief.
	stored := 0
	for add(strings.Repeat("ä", 500), true) != nil {
		stored++
		if stored > 30 {
			t.Fatal("the size of the rules has no limit")
		}
	}
	if stored != 15 {
		t.Errorf("%d rules fit, want 15", stored)
	}
	off := add(strings.Repeat("ö", 500), false)
	if off == nil {
		t.Fatal("a disabled rule takes no room in the brief")
	}
	expectProblem(t, e.do(http.MethodPatch, "/orchestrator/rules/"+off.Id.String(), map[string]any{"enabled": true}), http.StatusConflict, gen.Conflict)
	for range 100 - stored - 1 {
		add("short", false)
	}
	if add("one too many", false) != nil {
		t.Error("the 101st rule was stored")
	}
}

func TestAProposedRuleCountsOnceAPersonAccepts(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	_, start := e.decide("Always ask before a release.")
	e.finish(start, done(map[string]any{"actions": []any{map[string]any{
		"operation": "createOrchestratorRule", "reason": "Asked for in the message.",
		"body": map[string]any{"text": "Ask before every release."},
	}}}))
	_, next := e.decide("And?")
	if strings.Contains(next.Brief, "# Rules of the person") {
		t.Fatalf("a proposed rule is in the brief:\n%s", next.Brief)
	}
	e.finish(next, done(nil))
	entry := e.newest()
	decode[gen.OrchestratorLogEntry](t, e.env.decide(entry.Id, "accept", nil), http.StatusOK)
	// The decision of the person wakes a turn.
	after := e.turn()
	if !strings.Contains(after.Brief, "Ask before every release.") {
		t.Errorf("the accepted rule is not in the brief:\n%s", after.Brief)
	}
}

// askToApprove has a turn ask a question whose first option approves the plan.
func askToApprove(t *testing.T) (*conversationEnv, *walker, gen.OrchestratorQuestion) {
	t.Helper()
	w := toPlanApproval(t)
	e := &conversationEnv{turnEnv: &turnEnv{schedEnv: w.e, project: w.project}}
	e.mode("built-in")
	m := e.say("What about the plan?")
	e.finish2(e.turn(), `{"outcome":"decide","comment":"A person decides."}`)
	start := e.starts()[len(e.starts())-1]
	e.finish(start, done(map[string]any{"message": map[string]any{"body": "Shall I?", "questions": []any{map[string]any{
		"title": "Approve the plan?", "body": "It changes one file.", "options": []any{
			map[string]any{"label": "Approve", "effects": []any{map[string]any{"task_id": w.task, "outcome": "approve"}}},
			map[string]any{"label": "Wait"},
		},
	}}}}))
	_ = m
	list := e.conversation()
	if len(list[0].Questions) != 1 {
		t.Fatalf("no question: %+v", list[0])
	}
	return e, w, list[0].Questions[0]
}

func (e *conversationEnv) answer(id uuid.UUID, body map[string]any) gen.OrchestratorQuestion {
	e.t.Helper()
	return decode[gen.OrchestratorQuestion](e.t, e.do(http.MethodPost, "/orchestrator/questions/"+id.String()+"/answer", body), http.StatusOK)
}

func TestAnAnswerAppliesItsEffectsAsThePerson(t *testing.T) {
	t.Parallel()
	e, w, q := askToApprove(t)
	got := e.answer(q.Id, map[string]any{"option": 0})
	if got.State != gen.QuestionAnswered || got.Options[0].Effects[0].State == nil || string(*got.Options[0].Effects[0].State) != "applied" {
		t.Fatalf("question = %+v", got)
	}
	if task := e.getTask(w.task); stepOf(task) == "plan_approval" {
		t.Errorf("the plan still waits: %s", stepOf(task))
	}
	if n := e.events("kind = 'person_decided' AND state = 'open'"); n == 0 {
		t.Error("the answer wakes nobody")
	}
	p := expectProblem(t, e.do(http.MethodPost, "/orchestrator/questions/"+q.Id.String()+"/answer", map[string]any{"option": 0}), http.StatusConflict, gen.Conflict)
	if got := deref(p.Detail); got != "The question is not open any more." {
		t.Errorf("detail = %q, want the reason", got)
	}
}

func TestAnEffectOnAnAnsweredRequestIsSkipped(t *testing.T) {
	t.Parallel()
	e, w, q := askToApprove(t)
	w.respond(map[string]any{"outcome": "approve"})
	before := stepOf(e.getTask(w.task))
	got := e.answer(q.Id, map[string]any{"option": 0})
	if string(*got.Options[0].Effects[0].State) != "skipped" || stepOf(e.getTask(w.task)) != before {
		t.Errorf("question = %+v", got)
	}
}

func TestFreeTextChangesNoTask(t *testing.T) {
	t.Parallel()
	e, w, q := askToApprove(t)
	got := e.answer(q.Id, map[string]any{"text": "Ask me tomorrow."})
	if got.AnswerId == nil {
		t.Fatalf("question = %+v", got)
	}
	w.at("plan_approval", "waiting_for_person")
	// Free text goes to the strong model at once.
	if start := e.turn(); !strings.Contains(start.Brief, "Ask me tomorrow.") || strings.Contains(start.Brief, "the first of two stages") {
		t.Errorf("brief:\n%s", start.Brief)
	}
}

func TestASortingThatEndsAfterTheUpgradeOnlyClosesItsRun(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	var run uuid.UUID
	err := e.pool.QueryRow(t.Context(), `WITH m AS (
			INSERT INTO messages (body, created_by_user_id, state) VALUES ('Fix it', $1, 'failed') RETURNING id),
		s AS (
			INSERT INTO sessions (message_id, step_key, step_name, runner_id, account, agent_type, model)
			SELECT m.id, 'sort', 'Sort', $2, 'personal', 'claude', '' FROM m RETURNING id)
		INSERT INTO runs (session_id, attempt, state, started_at) SELECT id, 1, 'running', now() FROM s RETURNING id`,
		e.user.ID, e.runner).Scan(&run)
	if err != nil {
		t.Fatal(err)
	}
	tasks := e.taskCount()
	e.finishRun(run, `{"outcome":"task","comment":"c","project_id":"`+e.project.Id.String()+`","title":"Late"}`)
	var state string
	if err := e.pool.QueryRow(t.Context(), "SELECT state FROM runs WHERE id = $1", run).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state == "running" || e.taskCount() != tasks {
		t.Errorf("run = %s, tasks = %d", state, e.taskCount()-tasks)
	}
}

func TestAUsageLimitCountsNoFailureOfTheTurn(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	e.say("Fix it")
	start := e.turn()
	until := e.clock.Now().Add(time.Hour)
	if err := e.run(engine.RunFinished{UsageLimit: true, UsageLimitUntil: &until}, start.RunID); err != nil {
		t.Fatal(err)
	}
	e.noTurn()
	if n := e.countRows("SELECT attempts FROM orchestrator_turns"); n != 0 {
		t.Errorf("attempts = %d", n)
	}
	e.clock.Advance(2 * time.Hour)
	e.exec("UPDATE runners SET last_seen_at = $1", e.clock.Now())
	e.turn()
}

// What matters from turn 1 is still in the brief of turn 200, and the brief
// does not grow with the history of the conversation.
func TestTurn200StillHoldsWhatMattersOfTurn1(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"no_reaction_minutes": 1440}), http.StatusOK)
	decode[gen.OrchestratorRule](t, e.do(http.MethodPost, "/orchestrator/rules", map[string]any{"text": "Never file a task on a Friday."}), http.StatusCreated)
	held := e.approvals(1)[0]
	// The text of the fixed rules of the release comes before the input.
	body := func(start engine.RunStart) int {
		return len(start.Brief) - strings.Index(start.Brief, "You are an agent of windkraft")
	}
	decideWith := func(text string, result map[string]any) engine.RunStart {
		_, start := e.decide(text)
		if n := body(start); n > brief.MaxDecideBytes+brief.MaxFixedBytes {
			t.Fatalf("the input of the strong model has %d bytes", n)
		}
		e.finish(start, result)
		return start
	}
	point := func(id string) map[string]any { return map[string]any{"id": id, "text": "Open point " + id + "."} }
	noted := func(open []any, closed []any) map[string]any {
		return map[string]any{"text": strings.Repeat("What happened so far. ", 100), "open": open, "closed": closed}
	}

	first := done(map[string]any{
		"actions": []any{map[string]any{"operation": "holdTask", "task_id": held, "reason": "r", "body": map[string]any{"reason": "Waits for the holidays."}}},
		"message": map[string]any{"body": "One question.", "questions": []any{map[string]any{
			"title": "Which database for the export?", "body": "b", "options": []any{map[string]any{"label": "A"}, map[string]any{"label": "B"}},
		}}},
	})
	first["notes"] = noted([]any{point("first")}, []any{})
	decideWith("Start.", first)

	last := ""
	for n := 2; n < 200; n++ {
		switch {
		case n%20 == 0:
			// An event: a person cancels a task.
			task := e.taskOfPriority(e.project.Id, fmt.Sprintf("Task %d %s", n, strings.Repeat("long ", 30)), "normal")
			e.cancel(task.Id)
			e.later(61 * time.Second)
			start := e.turn()
			result := done(nil)
			result["notes"] = noted([]any{point("first"), point(last)}, []any{})
			e.finish(start, result)
		case n%5 == 0:
			id := fmt.Sprintf("p%d", n)
			closed := []any{}
			if last != "" {
				closed = append(closed, map[string]any{"id": last, "reason": "Done."})
			}
			result := done(nil)
			result["notes"] = noted([]any{point("first"), point(id)}, closed)
			decideWith(fmt.Sprintf("Change %d: %s", n, strings.Repeat("words of a person ", 40)), result)
			last = id
		default:
			e.say(fmt.Sprintf("Message %d: %s", n, strings.Repeat("words of a person ", 30)))
			start := e.turn()
			if got := body(start); got > brief.MaxSortStageBytes+brief.MaxFixedBytes {
				t.Fatalf("the input of the small model has %d bytes", got)
			}
			e.finish(start, map[string]any{"outcome": "done", "comment": "Read.", "message": map[string]any{"body": strings.Repeat("an answer ", 40)}})
		}
	}
	start := decideWith("And now?", done(map[string]any{"notes": noted([]any{point("first"), point(last)}, []any{})}))
	if n := e.countRows("SELECT count(*) FROM orchestrator_turns WHERE state = 'done'"); n != 200 {
		t.Fatalf("%d turns, want 200", n)
	}
	for _, want := range []string{"Waits for the holidays.", "Which database for the export?", "Never file a task on a Friday.", "Open point first."} {
		if !strings.Contains(start.Brief, want) {
			t.Errorf("the brief of turn 200 lacks %q:\n%s", want, start.Brief)
		}
	}
}
