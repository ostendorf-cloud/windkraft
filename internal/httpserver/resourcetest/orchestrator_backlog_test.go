// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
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

func TestTheOrchestratorStartsOnlyWhatItPutIntoTheBacklog(t *testing.T) {
	t.Parallel()
	// Each case leaves a task in the backlog that somebody else put there.
	cases := map[string]func(t *testing.T, e *schedEnv, project uuid.UUID, token string) uuid.UUID{
		"a person filed it": func(t *testing.T, e *schedEnv, project uuid.UUID, _ string) uuid.UUID {
			return decode[gen.Task](t, e.do(http.MethodPost, "/tasks",
				map[string]any{"project_id": project, "title": "x", "state": "backlog"}), http.StatusCreated).Id
		},
		"an agent filed it": func(_ *testing.T, e *schedEnv, project uuid.UUID, _ string) uuid.UUID {
			return e.task(project, "backlog", "")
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
	for name, setUp := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, project, token := actingEnv(t)
			id := setUp(t, e, project.Id, token)
			before := len(e.entries("?limit=50"))

			expectProblem(t, e.start(token, id), http.StatusConflict, gen.InvalidState)
			if got := e.getTask(id); got.State != gen.TaskState(engine.StateBacklog) {
				t.Errorf("state = %s", got.State)
			}
			if after := len(e.entries("?limit=50")); after != before {
				t.Errorf("a refused start wrote an entry: %d, then %d", before, after)
			}
		})
	}
}

func TestTheOrchestratorDoesNotStartATaskOfASourceRule(t *testing.T) {
	t.Parallel()
	e := newIncomingEnv(t, incomingOptions{github: true})
	e.project("web", e.workflow("wf", "work").Id)
	decode[gen.Source](t, e.do(http.MethodPost, "/sources", map[string]any{
		"kind": "github", "name": "Web issues", "repository": "example/web", "start_labels": []string{"windkraft"},
	}), http.StatusCreated)
	e.githubHook("issues", "opened", "windkraft")
	var id uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT id FROM tasks WHERE state = 'backlog' AND created_by = 'source'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	token := e.orchestratorToken()

	expectProblem(t, e.start(token, id), http.StatusConflict, gen.InvalidState)
	if got := e.getTask(id); got.State != gen.TaskState(engine.StateBacklog) {
		t.Errorf("state = %s", got.State)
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
	e.byPerson(id, "activate")
	e.byPerson(id, "defer")

	expectProblem(t, e.decide(proposal.Id, "accept", nil), http.StatusConflict, gen.InvalidState)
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
		// A person parked it, so it waits for the person.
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
