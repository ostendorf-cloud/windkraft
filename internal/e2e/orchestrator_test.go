// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// TestTheOrchestratorApprovesAPlanOnTheCommandLine takes the way of an outside
// session: it approves a plan with its token and the command line client, the
// run starts, a person takes the approval back and the task plans again.
func TestTheOrchestratorApprovesAPlanOnTheCommandLine(t *testing.T) {
	w := newWorld(t, 1)
	w.script(ok(questionsResult), ok(namedPlanResult), agentEntry{Mode: "hang"}, agentEntry{Mode: "hang"})
	task := w.newTask("Add cursor pagination")
	got := w.waitAt(task.Id, "answers", "waiting_for_person")
	w.respond(got, map[string]any{"outcome": "answered", "answers": []map[string]any{{"question_id": "q1", "answer": "cursor"}}})
	got = w.waitAt(task.Id, "plan_approval", "waiting_for_person")

	mode := gen.ModeExternal
	if status, data := w.do(http.MethodPatch, "/orchestrator", gen.OrchestratorUpdate{Mode: &mode}); status != http.StatusOK {
		t.Fatalf("turn on: %d %s", status, data)
	}
	secret := post[gen.OrchestratorTokenCreated](w, "/orchestrator/token", nil, http.StatusCreated).Token
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e").WithReason("The plan is small.")
	approve := gen.HumanResponse{RequestId: got.PendingRequest.Id, Outcome: "approve"}
	if _, err := c.RespondToTask(t.Context(), task.Id, approve); err != nil {
		t.Fatalf("RespondToTask: %v", err)
	}
	w.waitAt(task.Id, "implement", "running")
	// Wait for the agent too: a run stopped before its start takes no entry of the script.
	w.eventually("the start of the implement agent", func() bool { return w.starts() >= 3 })
	entries, err := c.ListOrchestratorLog(t.Context(), windkraftcli.OrchestratorLogFilter{}, 10)
	if err != nil || len(entries) != 1 || entries[0].State != gen.EntryDone || entries[0].Key != gen.KeyPlan {
		t.Fatalf("log = %+v, %v", entries, err)
	}

	comment := "The plan lacks the docs."
	post[gen.OrchestratorLogEntry](w, "/orchestrator/log/"+entries[0].Id.String()+"/take-back", gen.OrchestratorTakeBackRequest{Comment: &comment}, http.StatusOK)
	w.waitAt(task.Id, "plan", "running")
	w.eventually("the brief of the new plan run", func() bool { return w.starts() >= 4 && strings.Contains(w.brief(4), comment) })
}

// TestTheOrchestratorPassesAPlanToAPerson passes a plan approval on with the
// token of the orchestrator: it then needs a person, with the reason.
func TestTheOrchestratorPassesAPlanToAPerson(t *testing.T) {
	w := newWorld(t, 1)
	w.script(ok(questionsResult), ok(namedPlanResult))
	mode := gen.ModeExternal
	if status, data := w.do(http.MethodPatch, "/orchestrator", gen.OrchestratorUpdate{Mode: &mode}); status != http.StatusOK {
		t.Fatalf("turn on: %d %s", status, data)
	}
	secret := post[gen.OrchestratorTokenCreated](w, "/orchestrator/token", nil, http.StatusCreated).Token
	task := w.newTask("Add cursor pagination")
	got := w.waitAt(task.Id, "answers", "waiting_for_person")
	w.respond(got, map[string]any{"outcome": "answered", "answers": []map[string]any{{"question_id": "q1", "answer": "cursor"}}})
	w.waitAt(task.Id, "plan_approval", "waiting_for_person")

	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e").WithReason("The cost is high.")
	if _, err := c.PassOnTask(t.Context(), task.Id, "Decide the cost.", ""); err != nil {
		t.Fatalf("PassOnTask: %v", err)
	}
	status, data := w.do(http.MethodGet, "/inbox?audience=person", nil)
	var inbox gen.InboxList
	if err := json.Unmarshal(data, &inbox); err != nil || status != http.StatusOK || len(inbox.Items) != 1 {
		t.Fatalf("inbox = %d %s", status, data)
	}
	item := inbox.Items[0]
	if item.Task == nil || item.Task.Id != task.Id || item.Task.PersonReason == nil || *item.Task.PersonReason != gen.PersonReasonPassedOn ||
		item.Task.PassedOnReason == nil || *item.Task.PassedOnReason != "Decide the cost." {
		t.Errorf("item = %s", data)
	}
	if item.Level != gen.NotificationLevelNormal {
		t.Errorf("level without one = %q, want normal", item.Level)
	}
	changed, err := c.SetTaskLevel(t.Context(), task.Id, gen.NotificationLevelImportant)
	if err != nil || changed.AttentionLevel == nil || *changed.AttentionLevel != gen.NotificationLevelImportant {
		t.Fatalf("SetTaskLevel = %v, %v", changed.AttentionLevel, err)
	}
}

// TestTheOrchestratorHoldsAnItemUntilAnotherTaskEnds holds an item with the
// token of the orchestrator. The hold ends when the awaited task ends.
func TestTheOrchestratorHoldsAnItemUntilAnotherTaskEnds(t *testing.T) {
	w := newWorld(t, 1)
	w.script(ok(questionsResult), agentEntry{Mode: "hang"})
	mode := gen.ModeExternal
	if status, data := w.do(http.MethodPatch, "/orchestrator", gen.OrchestratorUpdate{Mode: &mode}); status != http.StatusOK {
		t.Fatalf("turn on: %d %s", status, data)
	}
	secret := post[gen.OrchestratorTokenCreated](w, "/orchestrator/token", nil, http.StatusCreated).Token
	task := w.newTask("Add cursor pagination")
	w.waitAt(task.Id, "answers", "waiting_for_person")
	other := w.newTask("Release the library")

	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e").WithReason("The release comes first.")
	held, err := c.HoldTask(t.Context(), task.Id, "Waits for the release.", &other.Id)
	if err != nil || held.Hold == nil || !held.Hold.HeldBy.ByOrchestrator {
		t.Fatalf("HoldTask: %+v, %v", held.Hold, err)
	}
	if status, data := w.do(http.MethodPost, "/tasks/"+other.Id.String()+"/cancel", nil); status != http.StatusOK {
		t.Fatalf("cancel: %d %s", status, data)
	}
	w.eventually("the end of the hold", func() bool {
		status, data := w.do(http.MethodGet, "/tasks/"+task.Id.String(), nil)
		var got gen.Task
		return status == http.StatusOK && json.Unmarshal(data, &got) == nil && got.Hold == nil
	})
}

// TestTheBuiltInOrchestratorTakesAMessageToAnApprovedPlan takes the way of the
// conversation: a message becomes a task, the plan waits, a turn approves it, a
// person takes the approval back and the next turn reads that.
func TestTheBuiltInOrchestratorTakesAMessageToAnApprovedPlan(t *testing.T) {
	w := newWorld(t, 2)
	mode := gen.ModeBuiltIn
	if status, data := w.do(http.MethodPatch, "/orchestrator", gen.OrchestratorUpdate{Mode: &mode}); status != http.StatusOK {
		t.Fatalf("turn on: %d %s", status, data)
	}
	create := `{"outcome":"done","comment":"A small change.","actions":[{"operation":"createTask","reason":"No open task covers it.","body":{"project_id":"` +
		w.project.Id.String() + `","title":"Add cursor pagination","description":"Please."}}]}`
	// Research asks nothing, so no answer of a person wakes a turn in between.
	w.script(ok(create), ok(result("no_questions", "Clear.")), ok(namedPlanResult))
	post[gen.OrchestratorMessage](w, "/orchestrator/messages", map[string]any{"body": "Add cursor pagination"}, http.StatusCreated)

	var task gen.Task
	w.eventually("the task of the message", func() bool {
		var list gen.TaskList
		status, data := w.do(http.MethodGet, "/tasks", nil)
		if status != http.StatusOK || json.Unmarshal(data, &list) != nil || len(list.Items) != 1 {
			return false
		}
		task = w.task(list.Items[0].Id)
		return true
	})
	got := w.waitAt(task.Id, "plan_approval", "waiting_for_person")

	// The waiting plan wakes a turn after a minute.
	approve := `{"outcome":"done","comment":"The plan is small.","notes":{"text":"Approved the plan.","open":[],"closed":[]},` +
		`"actions":[{"operation":"respondToTask","reason":"The plan is small.","task_id":"` + task.Id.String() +
		`","body":{"request_id":"` + got.PendingRequest.Id.String() + `","outcome":"approve"}}]}`
	w.script(ok(approve), agentEntry{Mode: "hang"}, agentEntry{Mode: "hang"}, agentEntry{Mode: "hang"})
	w.clock.Advance(2 * time.Minute)
	w.waitAt(task.Id, "implement", "running")
	w.eventually("the start of the implement agent", func() bool { return w.starts() >= 5 })

	var log gen.OrchestratorLogList
	status, data := w.do(http.MethodGet, "/orchestrator/log", nil)
	if status != http.StatusOK || json.Unmarshal(data, &log) != nil {
		t.Fatalf("log: %d %s", status, data)
	}
	var entry gen.OrchestratorLogEntry
	for _, e := range log.Items {
		if e.Key == gen.KeyPlan {
			entry = e
		}
	}
	comment := "The plan lacks the docs."
	post[gen.OrchestratorLogEntry](w, "/orchestrator/log/"+entry.Id.String()+"/take-back", gen.OrchestratorTakeBackRequest{Comment: &comment}, http.StatusOK)
	w.clock.Advance(2 * time.Minute)
	w.eventually("the next turn to read what the person did", func() bool {
		for n := 5; n <= w.starts(); n++ {
			if b := w.brief(n); strings.Contains(b, "its orchestrator, for one turn") && strings.Contains(b, "took the action") {
				return true
			}
		}
		return false
	})
}

// TestASessionOutsideTakesAMessageToAPlan takes the way of a session outside:
// a person writes a message, the session waits for it, creates a task that
// names the message, answers and saves its notes. It hears nothing until the
// task waits for its plan. A turn it does not finish is delivered again.
func TestASessionOutsideTakesAMessageToAPlan(t *testing.T) {
	w := newWorld(t, 1)
	mode := gen.ModeExternal
	if status, data := w.do(http.MethodPatch, "/orchestrator", gen.OrchestratorUpdate{Mode: &mode}); status != http.StatusOK {
		t.Fatalf("turn on: %d %s", status, data)
	}
	secret := post[gen.OrchestratorTokenCreated](w, "/orchestrator/token", nil, http.StatusCreated).Token
	client := func() *windkraftcli.Client {
		return windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	}
	c := client()
	// wait asks like `orchestrator wait`: the first question registers it.
	wait := func() (func() *gen.OrchestratorDeliveredTurn, *gen.OrchestratorDeliveredTurn) {
		first, err := c.TakeTurn(t.Context(), nil)
		if err != nil || first.Turn != nil {
			t.Fatalf("first question = %+v, %v", first, err)
		}
		ask := func() *gen.OrchestratorDeliveredTurn {
			d, err := c.TakeTurn(t.Context(), &first.WaitId)
			if err != nil {
				t.Fatalf("TakeTurn: %v", err)
			}
			return d.Turn
		}
		return ask, ask()
	}

	m := post[gen.OrchestratorMessage](w, "/orchestrator/messages", map[string]any{"body": "Add cursor pagination"}, http.StatusCreated)
	_, turn := wait()
	if turn == nil || !strings.Contains(turn.Brief, "Add cursor pagination") {
		t.Fatalf("turn = %+v", turn)
	}
	// A new wait before the notes gets the message again.
	_, again := wait()
	if again == nil || again.Id == turn.Id || !strings.Contains(again.Brief, "The turn before was not finished") {
		t.Fatalf("again = %+v", again)
	}

	w.script(ok(result("no_questions", "Clear.")), ok(namedPlanResult))
	writer := client().WithReason("No open task covers it.").WithMessage(m.Id.String())
	task, err := writer.CreateTask(t.Context(), gen.TaskCreate{ProjectId: w.project.Id, Title: "Add cursor pagination"})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := c.WriteTurnMessage(t.Context(), again.Id, gen.OrchestratorTurnMessage{Body: "I filed it."}); err != nil {
		t.Fatalf("WriteTurnMessage: %v", err)
	}
	notes := map[string]any{"text": "Filed the pagination.", "open": []any{}, "closed": []any{}}
	if _, err := c.SaveTurnNotes(t.Context(), again.Id, notes); err != nil {
		t.Fatalf("SaveTurnNotes: %v", err)
	}
	got := get[gen.OrchestratorMessage](w, "/orchestrator/messages/"+m.Id.String())
	if len(got.Actions) != 1 || got.Actions[0].Task == nil || got.Actions[0].Task.Id != task.Id {
		t.Fatalf("actions of the message = %+v", got.Actions)
	}

	ask, next := wait()
	if next != nil {
		t.Fatalf("a turn without news: %s", next.Brief)
	}
	w.waitAt(task.Id, "plan_approval", "waiting_for_person")
	w.clock.Advance(2 * time.Minute)
	w.eventually("the turn of the waiting plan", func() bool {
		next = ask()
		return next != nil
	})
	if !strings.Contains(next.Brief, "Add cursor pagination") || !strings.Contains(next.Brief, "Filed the pagination.") {
		t.Errorf("brief = %s", next.Brief)
	}
}

// A message asks to discuss a subject: the task waits in the backlog, two models
// answer and disagree on one point, and the conversation gets the answer.
func TestTheBuiltInOrchestratorDiscussesASubjectWithSeveralModels(t *testing.T) {
	w := newWorld(t, 2)
	mode := gen.ModeBuiltIn
	if status, data := w.do(http.MethodPatch, "/orchestrator", map[string]any{
		"mode": mode, "authority": []map[string]any{{"key": "opinions", "mode": "alone"}},
	}); status != http.StatusOK {
		t.Fatalf("turn on: %d %s", status, data)
	}
	create := `{"outcome":"done","comment":"A discussion.","notes":{"text":"Asked two models.","open":[],"closed":[]},"actions":[` +
		`{"operation":"createTask","reason":"No task yet.","body":{"project_id":"` + w.project.Id.String() +
		`","title":"Should we do X?","description":"Should we do X?","state":"backlog"}},` +
		`{"operation":"requestTaskOpinions","after":0,"reason":"A person asked for it.","body":{"models":[` +
		`{"provider":"claude","model":"opus"},{"provider":"claude","model":"sonnet"}]}}]}`
	reactions := `{"outcome":"reactions","comment":"c","reactions":[{"id":"p1","reaction":"disagree","reason":"Load differs."}]}`
	answer := `{"outcome":"done","comment":"Answered.","notes":{"text":"Answered.","open":[],"closed":[]},` +
		`"message":{"body":"They disagree on the setting."}}`
	w.script(
		ok(`{"outcome":"decide","comment":"Several models."}`), ok(create),
		ok(result("opinion", "First view.")), ok(result("opinion", "Second view.")),
		ok(`{"outcome":"summary","comment":"c","agreed":[],"disputed":[{"id":"p1","statement":"It needs a setting.",`+
			`"positions":[{"number":1,"position":"No."},{"number":2,"position":"Yes."}]}],"recommendation":"Do it.","decision":"Start now?"}`),
		ok(reactions), ok(reactions),
		ok(`{"outcome":"recommendation","comment":"c","recommendation":"Make it a setting.","decision":"Which number?"}`),
		ok(answer),
	)
	post[gen.OrchestratorMessage](w, "/orchestrator/messages", map[string]any{"body": "Discuss with the others whether we should do X"}, http.StatusCreated)

	var messages gen.OrchestratorMessageList
	w.eventually("the answer in the conversation", func() bool {
		messages = get[gen.OrchestratorMessageList](w, "/orchestrator/messages")
		return messages.Items[0].Body == "They disagree on the setting."
	})
	asked := messages.Items[len(messages.Items)-1]
	if len(asked.Actions) != 2 || asked.Actions[1].Task == nil || asked.Actions[1].Round == nil || *asked.Actions[1].Round != gen.OpinionRoundStateDone {
		t.Fatalf("actions = %+v", asked.Actions)
	}
	id := asked.Actions[1].Task.Id
	// The turn that answered got the round with the link to the task.
	got := w.brief(w.starts())
	for _, want := range []string{"A round of opinions ended", "It needs a setting.", origin + "/app/tasks/" + id.String()} {
		if !strings.Contains(got, want) {
			t.Errorf("the brief lacks %q:\n%s", want, got)
		}
	}
	if task := w.task(id); task.State != gen.TaskStateBacklog || task.CurrentRunId != nil {
		t.Errorf("the workflow started: %+v", task)
	}
	if n := w.starts(); n != 9 {
		t.Errorf("%d runs started, want 9", n)
	}
}

// TestFreeSlotsWakeTheOrchestratorThatStartsFromTheBacklog: a person files a
// task into the backlog, the free slot wakes a turn, the turn starts the task
// and its run begins.
func TestFreeSlotsWakeTheOrchestratorThatStartsFromTheBacklog(t *testing.T) {
	w := newWorld(t, 1)
	state := gen.TaskCreateStateBacklog
	// Filed while the orchestrator is off, so the script is ready before a turn.
	task := post[gen.Task](w, "/tasks", gen.TaskCreate{ProjectId: w.project.Id, Title: "Add cursor pagination", State: &state}, http.StatusCreated)
	start := `{"outcome":"done","comment":"A slot is free.","notes":{"text":"Started the task.","open":[],"closed":[]},` +
		`"actions":[{"operation":"activateTask","reason":"A slot is free.","task_id":"` + task.Id.String() + `"}]}`
	w.script(ok(start), agentEntry{Mode: "hang"}, agentEntry{Mode: "hang"})
	mode := gen.ModeBuiltIn
	if status, data := w.do(http.MethodPatch, "/orchestrator", map[string]any{
		"mode": mode, "authority": []map[string]any{{"key": "start_others", "mode": "alone"}},
	}); status != http.StatusOK {
		t.Fatalf("turn on: %d %s", status, data)
	}

	w.waitAt(task.Id, "research", "running")
	w.eventually("the start of the research agent", func() bool { return w.starts() >= 2 })
	if b := w.brief(1); !strings.Contains(b, "free and no task is ready") || !strings.Contains(b, "Add cursor pagination") {
		t.Errorf("brief of the turn = %s", b)
	}
}
