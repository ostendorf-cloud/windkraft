// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// change patches a task and returns it.
func (w *walker) change(body map[string]any) gen.Task {
	w.t.Helper()
	return decode[gen.Task](w.t, w.e.do(http.MethodPatch, "/tasks/"+w.task.String(), body), http.StatusOK)
}

func (e *env) requestCreatedAt(id uuid.UUID) time.Time {
	e.t.Helper()
	var at time.Time
	if err := e.pool.QueryRow(e.t.Context(), "SELECT created_at FROM human_requests WHERE id = $1", id).Scan(&at); err != nil {
		e.t.Fatal(err)
	}
	return at
}

func TestAnApprovalCountsForTheTextThatWasSeen(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, outcome string
		change        map[string]any
	}{
		{"approve after another description", "approve", map[string]any{"description": "## Another plan"}},
		{"approve after another title", "approve", map[string]any{"title": "Another title"}},
		{"reject after another description", "reject", map[string]any{"description": "## Another plan"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := toPlanApproval(t)
			seen := w.e.getTask(w.task)
			created := w.e.requestCreatedAt(seen.PendingRequest.Id)

			changed := w.change(tt.change)
			if changed.PendingRequest == nil || changed.PendingRequest.Id == seen.PendingRequest.Id {
				t.Fatalf("request = %+v, want a new ID", changed.PendingRequest)
			}
			if got := w.e.requestCreatedAt(changed.PendingRequest.Id); !got.Equal(created) {
				t.Errorf("created_at = %s, want %s", got, created)
			}
			old := answer(seen, tt.outcome)
			old["comment"] = "No."
			expectProblem(t, w.e.do(http.MethodPost, respondPath(seen), old), http.StatusConflict, gen.Conflict)
			w.at("plan_approval", "waiting_for_person")

			now := answer(changed, tt.outcome)
			now["comment"] = "No."
			decode[gen.Task](t, w.e.do(http.MethodPost, respondPath(changed), now), http.StatusOK)
		})
	}
}

func TestAnApprovalKeepsItsIDWhileTheTextStays(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	seen := w.e.getTask(w.task)
	for _, body := range []map[string]any{
		{"title": seen.Title, "description": seen.Description},
		{"priority": "high"},
	} {
		got := w.change(body)
		if got.PendingRequest == nil || got.PendingRequest.Id != seen.PendingRequest.Id {
			t.Errorf("%v: request = %+v, want the same ID", body, got.PendingRequest)
		}
	}
}

func TestQuestionsKeepTheirRequestWhenTheTextChanges(t *testing.T) {
	t.Parallel()
	w := toAnswers(t)
	seen := w.e.getTask(w.task)
	got := w.change(map[string]any{"title": "Another title", "description": "Another text."})
	if got.PendingRequest == nil || got.PendingRequest.Id != seen.PendingRequest.Id {
		t.Fatalf("request = %+v, want the same ID", got.PendingRequest)
	}
	if got.PendingRequest.Questions == nil || len(*got.PendingRequest.Questions) != len(*seen.PendingRequest.Questions) {
		t.Errorf("questions = %+v", got.PendingRequest.Questions)
	}
}

func TestANewTitleRenewsTheRequestOfAConcept(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	concept := e.builtins()["Concept"]
	project := e.project("shop", e.workflows()["Default"].Id)
	task := e.atApproval(project.Id, concept.Id)

	got := decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"title": "A new title"}), http.StatusOK)
	if got.PendingRequest == nil || got.PendingRequest.Id == task.PendingRequest.Id {
		t.Fatalf("request = %+v, want a new ID", got.PendingRequest)
	}
	expectProblem(t, e.do(http.MethodPost, respondPath(task), answer(task, "approve")), http.StatusConflict, gen.Conflict)
}

func TestAProposalForAnOlderPlanIsNotAccepted(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	token := w.e.orchestratorToken()
	w.e.planAuthority("ask")
	entry := decode[gen.OrchestratorLogEntry](t, w.orchestratorRespond(token, map[string]any{"outcome": "approve"}), http.StatusAccepted)

	w.change(map[string]any{"description": "## Another plan"})

	expectProblem(t, w.e.decide(entry.Id, "accept", nil), http.StatusConflict, gen.Conflict)
	w.at("plan_approval", "waiting_for_person")
	if got := w.e.newest(); got.State != gen.EntryProposed {
		t.Errorf("state = %s", got.State)
	}
}

// TestAReadNeverPairsTheOldTextWithTheNewRequest holds a read between the
// task and its request and changes both there.
func TestAReadNeverPairsTheOldTextWithTheNewRequest(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	before := w.e.getTask(w.task)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	// The lock stops the read when it comes to the request: the task is read by then.
	edit, err := w.e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = edit.Rollback(context.WithoutCancel(ctx)) }()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := edit.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("LOCK TABLE human_requests IN ACCESS EXCLUSIVE MODE")

	read := make(chan *httptest.ResponseRecorder, 1)
	go func() { read <- w.e.do(http.MethodGet, "/tasks/"+w.task.String(), nil) }()
	if err := dbtest.Wait(ctx, 30*time.Second, "a read waiting on human_requests", func(ctx context.Context) (bool, int, error) {
		var n int
		err := w.e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks l JOIN pg_database d ON d.oid = l.database
			WHERE d.datname = current_database() AND NOT l.granted AND l.relation = 'human_requests'::regclass`).Scan(&n)
		return n > 0, n, err
	}); err != nil {
		t.Fatal(err)
	}
	exec("UPDATE tasks SET description = '## Another plan' WHERE id = $1", w.task)
	exec("UPDATE human_requests SET id = uuidv7() WHERE task_id = $1 AND closed_at IS NULL", w.task)
	if err := edit.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	got := decode[gen.Task](t, recv(t, read, "the read"), http.StatusOK)
	if got.PendingRequest == nil || got.PendingRequest.Id != before.PendingRequest.Id || got.Description != before.Description {
		t.Errorf("read %q with request %+v, want %q with %s", got.Description, got.PendingRequest, before.Description, before.PendingRequest.Id)
	}
}
