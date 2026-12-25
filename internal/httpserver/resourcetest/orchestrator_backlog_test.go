// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func (e *env) park(token string, task uuid.UUID) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.asToken(token, http.MethodPost, "/tasks/"+task.String()+"/defer", "why", nil)
}

func (e *env) start(token string, task uuid.UUID) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.asToken(token, http.MethodPost, "/tasks/"+task.String()+"/activate", "why", nil)
}

// byPerson does an action on a task as the signed-in person.
func (e *env) byPerson(task uuid.UUID, action string) {
	e.t.Helper()
	decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+task.String()+"/"+action, nil), http.StatusOK)
}

// filed files a task into the backlog with the token of the orchestrator.
func (e *env) filed(token string, project uuid.UUID) uuid.UUID {
	e.t.Helper()
	return decode[gen.Task](e.t, e.asToken(token, http.MethodPost, "/tasks", "why",
		map[string]any{"project_id": project, "title": "Filed", "state": "backlog"}), http.StatusCreated).Id
}

func (e *env) setAuthority(tasks, runs string) {
	e.t.Helper()
	e.authority("tasks", tasks)
	e.authority("runs", runs)
}

func (e *env) wantTakeBack(entry uuid.UUID, reason gen.OrchestratorTakeBackReason) {
	e.t.Helper()
	for _, got := range e.entries("?limit=50") {
		if got.Id != entry {
			continue
		}
		if got.TakeBack.Possible || got.TakeBack.Reason == nil || *got.TakeBack.Reason != reason {
			e.t.Errorf("take_back = %+v, want %s", got.TakeBack, reason)
		}
		expectProblem(e.t, e.decide(entry, "take-back", nil), http.StatusConflict, gen.InvalidState)
		return
	}
	e.t.Fatalf("no entry %s", entry)
}

// running returns a walker whose task has a running run of the first step, with
// the token of the orchestrator.
func running(t *testing.T) (*walker, string) {
	t.Helper()
	w := newWalker(t, false)
	token := w.e.orchestratorToken()
	w.settle()
	w.at("research", "running")
	return w, token
}

func TestTheOrchestratorParksARunningTaskAndStartsIt(t *testing.T) {
	t.Parallel()
	w, token := running(t)

	if got := decode[gen.Task](t, w.e.park(token, w.task), http.StatusOK); got.State != gen.TaskState(engine.StateBacklog) {
		t.Fatalf("state = %s", got.State)
	}
	if len(w.e.hub.stops) != 1 {
		t.Errorf("stopped runs = %d, want 1", len(w.e.hub.stops))
	}
	entry := w.e.newest()
	if entry.State != gen.EntryDone || entry.Key != gen.KeyTasks || entry.Operation != "deferTask" || !entry.TakeBack.Possible ||
		(*entry.Result)["backlog_stay_id"] == nil {
		t.Fatalf("entry = %+v", entry)
	}

	decode[gen.Task](t, w.e.start(token, w.task), http.StatusOK)
	w.settle()
	w.at("research", "running")
	if got := w.e.newest(); got.Operation != "activateTask" || got.Key != gen.KeyTasks || !got.TakeBack.Possible {
		t.Errorf("entry = %+v", got)
	}
	// The park is over: the task was started since.
	w.e.wantTakeBack(entry.Id, gen.TakeBackBacklogChanged)
}

// A start of a task that somebody else put into the backlog follows
// start_others, whatever tasks says.
func TestTasksOfOthersFollowStartOthers(t *testing.T) {
	t.Parallel()
	// Each case leaves a task in the backlog that somebody else put there.
	cases := map[string]func(t *testing.T, e *schedEnv, project uuid.UUID, token string) uuid.UUID{
		"a person filed it": func(t *testing.T, e *schedEnv, project uuid.UUID, _ string) uuid.UUID {
			return decode[gen.Task](t, e.do(http.MethodPost, "/tasks",
				map[string]any{"project_id": project, "title": "x", "state": "backlog"}), http.StatusCreated).Id
		},
		"an agent filed it": func(_ *testing.T, e *schedEnv, project uuid.UUID, _ string) uuid.UUID {
			id := e.task(project, "backlog", "")
			// The server writes the stay of every task; a direct insert does not.
			e.exec("INSERT INTO task_stays (task_id, state, started_at) VALUES ($1, 'backlog', now())", id)
			return id
		},
		"a person parked it": func(t *testing.T, e *schedEnv, project uuid.UUID, token string) uuid.UUID {
			id := decode[gen.Task](t, e.asToken(token, http.MethodPost, "/tasks", "why",
				map[string]any{"project_id": project, "title": "x"}), http.StatusCreated).Id
			e.byPerson(id, "defer")
			return id
		},
		"a person started and parked it again": func(_ *testing.T, e *schedEnv, project uuid.UUID, token string) uuid.UUID {
			id := e.filed(token, project)
			e.byPerson(id, "activate")
			e.byPerson(id, "defer")
			return id
		},
		"a person reopened it": func(_ *testing.T, e *schedEnv, project uuid.UUID, token string) uuid.UUID {
			id := e.filed(token, project)
			e.byPerson(id, "cancel")
			e.byPerson(id, "reopen")
			return id
		},
		"the copy of a canceled task": func(t *testing.T, e *schedEnv, project uuid.UUID, token string) uuid.UUID {
			id := e.filed(token, project)
			decode[gen.Task](t, e.asToken(token, http.MethodPost, "/tasks/"+id.String()+"/cancel", "why", nil), http.StatusOK)
			got := decode[gen.OrchestratorLogEntry](t, e.decide(e.newest().Id, "take-back", nil), http.StatusOK)
			restored, err := uuid.Parse((*got.Result)["new_task_id"].(string))
			if err != nil {
				t.Fatal(err)
			}
			return restored
		},
	}
	modes := []struct {
		mode   string
		status int
		state  gen.OrchestratorEntryState
	}{
		{"", http.StatusAccepted, gen.EntryProposed},
		{"alone", http.StatusOK, gen.EntryDone},
		{"never", http.StatusForbidden, gen.EntryRefused},
	}
	for name, setUp := range cases {
		for _, m := range modes {
			t.Run(name+"/"+m.mode, func(t *testing.T) {
				t.Parallel()
				e, project, token := actingEnv(t)
				id := setUp(t, e, project.Id, token)
				// The key of its own tasks decides nothing here.
				e.authority("tasks", "never")
				if m.mode != "" {
					e.authority("start_others", m.mode)
				}

				if rec := e.start(token, id); rec.Code != m.status {
					t.Fatalf("status = %d, want %d: %s", rec.Code, m.status, rec.Body)
				}
				if got := e.newest(); got.Operation != "activateTask" || got.Key != gen.KeyStartOthers || got.State != m.state {
					t.Errorf("entry = %+v", got)
				}
				if got := e.getTask(id); (got.State == gen.TaskState(engine.StateBacklog)) == (m.state == gen.EntryDone) {
					t.Errorf("state = %s", got.State)
				}
			})
		}
	}
}

func TestStartOthersAtNeverDoesNotStopAnOwnStart(t *testing.T) {
	t.Parallel()
	e, project, token := actingEnv(t)
	id := e.filed(token, project.Id)
	e.authority("start_others", "never")
	decode[gen.Task](t, e.start(token, id), http.StatusOK)
	if got := e.newest(); got.Key != gen.KeyTasks || got.State != gen.EntryDone {
		t.Errorf("entry = %+v", got)
	}
}

// What came from outside text waits for a person in every mode.
func TestTheOrchestratorDoesNotStartATaskFromASource(t *testing.T) {
	t.Parallel()
	setUp := func(t *testing.T, startLabel string) (*incomingEnv, uuid.UUID, string) {
		t.Helper()
		e := newIncomingEnv(t, incomingOptions{github: true})
		e.project("web", e.workflow("wf", "work").Id)
		decode[gen.Source](t, e.do(http.MethodPost, "/sources", map[string]any{
			"kind": "github", "name": "Web issues", "repository": "example/web", "start_labels": []string{"windkraft"},
		}), http.StatusCreated)
		e.githubHook("issues", "opened", startLabel)
		if startLabel != "windkraft" {
			items := e.items("waiting").Items
			decode[gen.IncomingItem](t, e.do(http.MethodPost, "/incoming/"+items[0].Id.String()+"/accept", nil), http.StatusOK)
		}
		var id uuid.UUID
		if err := e.pool.QueryRow(t.Context(), `SELECT task_id FROM incoming_items`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return e, id, e.orchestratorToken()
	}
	cases := map[string]func(t *testing.T) (*incomingEnv, uuid.UUID, string){
		"a source rule started it": func(t *testing.T) (*incomingEnv, uuid.UUID, string) {
			return setUp(t, "windkraft")
		},
		"a person accepted the item and parked it": func(t *testing.T) (*incomingEnv, uuid.UUID, string) {
			e, id, token := setUp(t, "bug")
			e.byPerson(id, "defer")
			return e, id, token
		},
		"the copy of a canceled task of a source": func(t *testing.T) (*incomingEnv, uuid.UUID, string) {
			e, id, token := setUp(t, "windkraft")
			decode[gen.Task](t, e.asToken(token, http.MethodPost, "/tasks/"+id.String()+"/cancel", "why", nil), http.StatusOK)
			got := decode[gen.OrchestratorLogEntry](t, e.decide(e.newest().Id, "take-back", nil), http.StatusOK)
			restored, err := uuid.Parse((*got.Result)["new_task_id"].(string))
			if err != nil {
				t.Fatal(err)
			}
			return e, restored, token
		},
	}
	for name, make := range cases {
		for _, mode := range []string{"alone", "ask", "never"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				t.Parallel()
				e, id, token := make(t)
				e.authority("tasks", mode)
				e.authority("start_others", mode)
				if got := e.getTask(id); got.State != gen.TaskState(engine.StateBacklog) {
					t.Fatalf("state = %s", got.State)
				}
				before := len(e.entries("?limit=50"))

				expectProblem(t, e.start(token, id), http.StatusConflict, gen.InvalidState)
				if after := len(e.entries("?limit=50")); after != before {
					t.Errorf("a refused start wrote an entry: %d, then %d", before, after)
				}
			})
		}
	}
}

func (e *env) holdAs(token string, task uuid.UUID) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.asToken(token, http.MethodPost, "/tasks/"+task.String()+"/hold", "why", map[string]any{"reason": "Not yet."})
}

// A hold of a person keeps the orchestrator from everything that would end it.
func TestAHoldOfAPersonStays(t *testing.T) {
	t.Parallel()
	hold := func(e *schedEnv, id uuid.UUID, until *uuid.UUID) {
		e.t.Helper()
		decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+id.String()+"/hold", holdBody("Not yet.", until)), http.StatusOK)
	}
	t.Run("in the backlog", func(t *testing.T) {
		t.Parallel()
		e, project, token := actingEnv(t)
		e.authority("start_others", "alone")
		id := e.filed(token, project.Id)
		hold(e, id, nil)
		path := "/tasks/" + id.String()
		for _, rec := range []*httptest.ResponseRecorder{
			e.start(token, id),
			e.asToken(token, http.MethodPost, path+"/cancel", "why", nil),
			e.asToken(token, http.MethodDelete, path+"/hold", "why", nil),
		} {
			expectProblem(t, rec, http.StatusConflict, gen.InvalidState)
		}
		if got := e.getTask(id); got.State != gen.TaskState(engine.StateBacklog) || got.Hold == nil {
			t.Fatalf("state %s, hold %+v", got.State, got.Hold)
		}
		// A person starts it, which ends the hold.
		e.byPerson(id, "activate")
		if got := e.getTask(id); got.Hold != nil {
			t.Errorf("hold = %+v", got.Hold)
		}
	})
	t.Run("on a waiting item", func(t *testing.T) {
		t.Parallel()
		w, token := running(t)
		w.e.apply(w.task, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonStepMissing})
		w.e.standsWith(w.task, gen.AttentionAudienceOrchestrator, "")
		hold(w.e, w.task, nil)
		expectProblem(t, w.e.park(token, w.task), http.StatusConflict, gen.InvalidState)
		expectProblem(t, w.e.asToken(token, http.MethodPost, "/tasks/"+w.task.String()+"/cancel", "why", nil), http.StatusConflict, gen.InvalidState)
		expectProblem(t, w.e.asToken(token, http.MethodDelete, "/tasks/"+w.task.String()+"/hold", "why", nil), http.StatusConflict, gen.InvalidState)
	})
	t.Run("set after the proposal", func(t *testing.T) {
		t.Parallel()
		e, project, token := actingEnv(t)
		id := e.filed(token, project.Id)
		e.authority("tasks", "ask")
		proposal := decode[gen.OrchestratorLogEntry](t, e.start(token, id), http.StatusAccepted)
		hold(e, id, nil)
		expectProblem(t, e.decide(proposal.Id, "accept", nil), http.StatusConflict, gen.InvalidState)
		if got := e.newest(); got.State != gen.EntryProposed {
			t.Errorf("state = %s", got.State)
		}
	})
	t.Run("its own hold stops nothing", func(t *testing.T) {
		t.Parallel()
		e, project, token := actingEnv(t)
		id := e.filed(token, project.Id)
		decode[gen.Task](t, e.holdAs(token, id), http.StatusOK)
		decode[gen.Task](t, e.asToken(token, http.MethodDelete, "/tasks/"+id.String()+"/hold", "why", nil), http.StatusOK)
		decode[gen.Task](t, e.holdAs(token, id), http.StatusOK)
		decode[gen.Task](t, e.start(token, id), http.StatusOK)
		if got := e.getTask(id); got.Hold != nil {
			t.Errorf("hold = %+v", got.Hold)
		}
	})
	t.Run("until a task is done", func(t *testing.T) {
		t.Parallel()
		e, project, token := actingEnv(t)
		id, awaited := e.filed(token, project.Id), e.filed(token, project.Id)
		hold(e, id, &awaited)
		expectProblem(t, e.start(token, id), http.StatusConflict, gen.InvalidState)
		e.exec("UPDATE tasks SET state = 'done' WHERE id = $1", awaited)
		e.tick()
		decode[gen.Task](t, e.start(token, id), http.StatusOK)
	})
}

// A start that a person takes back is not repeated by a later turn.
func TestTakingBackAStartHoldsTheTask(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ comment, reason string }{
		"without a comment": {"", "A person took the start back."},
		"with a comment":    {"After the release.", "After the release."},
		"with a long one":   {strings.Repeat("ü", 600), strings.Repeat("ü", 500)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, project, token := actingEnv(t)
			e.authority("start_others", "alone")
			id := decode[gen.Task](t, e.do(http.MethodPost, "/tasks",
				map[string]any{"project_id": project.Id, "title": "x", "state": "backlog"}), http.StatusCreated).Id
			decode[gen.Task](t, e.start(token, id), http.StatusOK)
			var body any
			if c.comment != "" {
				body = map[string]any{"comment": c.comment}
			}
			decode[gen.OrchestratorLogEntry](t, e.decide(e.newest().Id, "take-back", body), http.StatusOK)

			got := e.getTask(id)
			if got.State != gen.TaskState(engine.StateBacklog) || got.Hold == nil || got.Hold.HeldBy.ByOrchestrator || got.Hold.Reason != c.reason {
				t.Fatalf("state %s, hold %+v", got.State, got.Hold)
			}
			expectProblem(t, e.start(token, id), http.StatusConflict, gen.InvalidState)
			decode[gen.Task](t, e.do(http.MethodDelete, "/tasks/"+id.String()+"/hold", nil), http.StatusOK)
			decode[gen.Task](t, e.start(token, id), http.StatusOK)
		})
	}
}

func TestTheOrchestratorParksNothingThatWaitsForAPerson(t *testing.T) {
	t.Parallel()
	t.Run("a human step", func(t *testing.T) {
		t.Parallel()
		w := toPlanApproval(t)
		token := w.e.orchestratorToken()
		expectProblem(t, w.e.park(token, w.task), http.StatusConflict, gen.InvalidState)
		w.at("plan_approval", "waiting_for_person")
		if got := w.e.entries(""); len(got) != 0 {
			t.Errorf("a refused park wrote an entry: %+v", got)
		}
	})
	t.Run("needs attention", func(t *testing.T) {
		t.Parallel()
		w := newWalker(t, false)
		w.settle()
		w.e.apply(w.task, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonStepMissing})
		token := w.e.orchestratorToken()
		expectProblem(t, w.e.park(token, w.task), http.StatusConflict, gen.InvalidState)
		if got := w.e.getTask(w.task); got.State != gen.TaskState(engine.StateNeedsAttention) {
			t.Errorf("state = %s", got.State)
		}
	})
	t.Run("an item of the orchestrator", func(t *testing.T) {
		t.Parallel()
		w, token := running(t)
		w.e.apply(w.task, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonStepMissing})
		w.e.standsWith(w.task, gen.AttentionAudienceOrchestrator, "")
		decode[gen.Task](t, w.e.park(token, w.task), http.StatusOK)
	})
}

func TestAParkThatStopsARunFollowsTheStricterKey(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		tasks, runs string
		status      int
		key         gen.OrchestratorKey
	}{
		"runs never": {"alone", "never", http.StatusForbidden, gen.KeyRuns},
		"runs ask":   {"alone", "ask", http.StatusAccepted, gen.KeyRuns},
		"never wins": {"ask", "never", http.StatusForbidden, gen.KeyRuns},
		"tasks ask":  {"ask", "alone", http.StatusAccepted, gen.KeyTasks},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, token := running(t)
			w.e.setAuthority(tc.tasks, tc.runs)
			if rec := w.e.park(token, w.task); rec.Code != tc.status {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body)
			}
			if got := w.e.newest(); got.Key != tc.key {
				t.Errorf("key = %s, want %s", got.Key, tc.key)
			}
			w.at("research", "running")
		})
	}
	t.Run("without a running run tasks alone counts", func(t *testing.T) {
		t.Parallel()
		e, project, token := actingEnv(t)
		id := e.filed(token, project.Id)
		e.byPerson(id, "activate")
		e.setAuthority("alone", "never")
		decode[gen.Task](t, e.park(token, id), http.StatusOK)
		if got := e.newest(); got.Key != gen.KeyTasks || got.State != gen.EntryDone {
			t.Errorf("entry = %+v", got)
		}
	})
	t.Run("a run started since the proposal", func(t *testing.T) {
		t.Parallel()
		e := newWalker(t, false)
		token := e.e.orchestratorToken()
		e.e.setAuthority("ask", "never")
		proposal := decode[gen.OrchestratorLogEntry](t, e.e.park(token, e.task), http.StatusAccepted)
		e.settle()
		e.at("research", "running")
		expectProblem(t, e.e.decide(proposal.Id, "accept", nil), http.StatusForbidden, gen.Forbidden)
		e.at("research", "running")
	})
}

func TestAProposedStartIsCheckedAgain(t *testing.T) {
	t.Parallel()
	e, project, token := actingEnv(t)
	id := e.filed(token, project.Id)
	e.authority("tasks", "ask")
	proposal := decode[gen.OrchestratorLogEntry](t, e.start(token, id), http.StatusAccepted)
	// A person started and parked it since, so it is a task of others now.
	e.byPerson(id, "activate")
	e.byPerson(id, "defer")
	e.authority("start_others", "never")

	expectProblem(t, e.decide(proposal.Id, "accept", nil), http.StatusForbidden, gen.Forbidden)
	if got := e.newest(); got.State != gen.EntryProposed {
		t.Errorf("state = %s", got.State)
	}
}

func TestParkAndStartAtNeverAreRefusedAndLogged(t *testing.T) {
	t.Parallel()
	e, project, token := actingEnv(t)
	id := e.filed(token, project.Id)
	e.authority("tasks", "never")

	expectProblem(t, e.start(token, id), http.StatusForbidden, gen.Forbidden)
	if got := e.newest(); got.State != gen.EntryRefused || got.Operation != "activateTask" {
		t.Errorf("entry = %+v", got)
	}
	e.byPerson(id, "activate")
	expectProblem(t, e.park(token, id), http.StatusForbidden, gen.Forbidden)
	if got := e.newest(); got.State != gen.EntryRefused || got.Operation != "deferTask" {
		t.Errorf("entry = %+v", got)
	}
}

func TestAPersonTakesAParkAndAStartBack(t *testing.T) {
	t.Parallel()
	t.Run("a park", func(t *testing.T) {
		t.Parallel()
		w, token := running(t)
		decode[gen.Task](t, w.e.park(token, w.task), http.StatusOK)
		got := decode[gen.OrchestratorLogEntry](t, w.e.decide(w.e.newest().Id, "take-back", nil), http.StatusOK)
		if got.State != gen.EntryTakenBack {
			t.Errorf("state = %s", got.State)
		}
		w.settle()
		w.at("research", "running")
	})
	t.Run("a start of a task that went on", func(t *testing.T) {
		t.Parallel()
		w := newWalker(t, false)
		token := w.e.orchestratorToken()
		id := w.e.filed(token, w.project.Id)
		decode[gen.Task](t, w.e.start(token, id), http.StatusOK)
		entry := w.e.newest()
		w.settle()
		if got := w.e.getTask(id); got.State != gen.TaskState(engine.StateActive) {
			t.Fatalf("state = %s", got.State)
		}
		decode[gen.OrchestratorLogEntry](t, w.e.decide(entry.Id, "take-back", nil), http.StatusOK)
		if got := w.e.getTask(id); got.State != gen.TaskState(engine.StateBacklog) {
			t.Fatalf("state = %s", got.State)
		}
		// The person holds it now, so no later turn starts it again.
		expectProblem(t, w.e.start(token, id), http.StatusConflict, gen.InvalidState)
	})
	t.Run("parked or started since", func(t *testing.T) {
		t.Parallel()
		e, project, token := actingEnv(t)
		id := e.filed(token, project.Id)
		decode[gen.Task](t, e.start(token, id), http.StatusOK)
		start := e.newest().Id
		decode[gen.Task](t, e.park(token, id), http.StatusOK)
		park := e.newest().Id
		e.wantTakeBack(start, gen.TakeBackBacklogChanged)
		e.byPerson(id, "activate")
		e.byPerson(id, "defer")
		e.wantTakeBack(park, gen.TakeBackBacklogChanged)
	})
	t.Run("a canceled task", func(t *testing.T) {
		t.Parallel()
		e, project, token := actingEnv(t)
		id := e.filed(token, project.Id)
		decode[gen.Task](t, e.start(token, id), http.StatusOK)
		start := e.newest().Id
		decode[gen.Task](t, e.park(token, id), http.StatusOK)
		park := e.newest().Id
		e.byPerson(id, "cancel")
		e.wantTakeBack(start, gen.TakeBackTaskFinished)
		e.wantTakeBack(park, gen.TakeBackTaskFinished)
	})
}
