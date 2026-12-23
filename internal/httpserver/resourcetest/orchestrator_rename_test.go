// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// removeBudget lets the orchestrator propose to remove the only budget.
func removeBudget(e *env, token string) gen.OrchestratorLogEntry {
	e.t.Helper()
	decode[[]gen.Budget](e.t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "claude", "monthly_usd": 5}}), http.StatusOK)
	return decode[gen.OrchestratorLogEntry](e.t, e.asToken(token, http.MethodPut, "/budgets", "why", []map[string]any{}), http.StatusAccepted)
}

func TestARemovedBudgetOfARenamedAccountIsNotTakenBack(t *testing.T) {
	t.Parallel()
	e, _, token := actingEnv(t)
	e.newAccount("claude")
	entry := removeBudget(e.env, token)
	decode[gen.OrchestratorLogEntry](t, e.decide(entry.Id, "accept", nil), http.StatusOK)
	decode[gen.ProviderAccount](t, e.patchAccount("claude", map[string]any{"name": "ultra"}), http.StatusOK)

	expectProblem(t, e.decide(entry.Id, "take-back", nil), http.StatusConflict, gen.Conflict)
	if got := decode[[]gen.Budget](t, e.do(http.MethodGet, "/budgets", nil), http.StatusOK); len(got) != 0 {
		t.Errorf("budgets = %+v", got)
	}
	if state := e.newest().State; state != gen.EntryDone {
		t.Errorf("state = %s", state)
	}
}

// duringARename sends a request while a rename holds the accounts. The rename
// then takes the row the request is about: a request that held it already would
// end both in a deadlock.
func (e *env) duringARename(row func(*sqlcgen.Queries) error, request func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	e.t.Helper()
	answer := make(chan *httptest.ResponseRecorder, 1)
	err := db.InTx(context.Background(), e.pool, func(q *sqlcgen.Queries) error {
		if err := q.LockProviderAccounts(context.Background()); err != nil {
			return err
		}
		go func() { answer <- request() }()
		if err := e.waiting(); err != nil {
			return err
		}
		return row(q)
	})
	if err != nil {
		e.t.Fatalf("transaction: %v", err)
	}
	return recv(e.t, answer, "the answer")
}

func TestSavesOfTheOrchestratorWaitForARename(t *testing.T) {
	t.Parallel()
	budgets := func(q *sqlcgen.Queries) error { return q.LockAccountBudgets(context.Background()) }
	t.Run("budgets", func(t *testing.T) {
		t.Parallel()
		e, _, token := actingEnv(t)
		e.newAccount("claude")
		entry := removeBudget(e.env, token)
		rec := e.duringARename(budgets, func() *httptest.ResponseRecorder { return e.decide(entry.Id, "accept", nil) })
		decode[gen.OrchestratorLogEntry](t, rec, http.StatusOK)

		rec = e.duringARename(budgets, func() *httptest.ResponseRecorder { return e.decide(entry.Id, "take-back", nil) })
		decode[gen.OrchestratorLogEntry](t, rec, http.StatusOK)
	})
	t.Run("workflow", func(t *testing.T) {
		t.Parallel()
		e, _, token := actingEnv(t)
		e.newAccount("claude")
		flow := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", flowOf("flow", "claude", "claude")), http.StatusCreated)
		row := func(q *sqlcgen.Queries) error {
			_, err := q.LockWorkflow(context.Background(), flow.Id)
			return err
		}
		seconds := 1234
		flow.Steps[0].Agent.TimeoutSeconds = &seconds
		body := gen.WorkflowReplace{Name: flow.Name, Rules: &flow.Rules, Steps: flow.Steps, Version: flow.Version}
		rec := e.duringARename(row, func() *httptest.ResponseRecorder {
			return e.asToken(token, http.MethodPut, "/workflows/"+flow.Id.String(), "why", body)
		})
		decode[gen.Workflow](t, rec, http.StatusOK)

		entry := e.newest()
		rec = e.duringARename(row, func() *httptest.ResponseRecorder { return e.decide(entry.Id, "take-back", nil) })
		decode[gen.OrchestratorLogEntry](t, rec, http.StatusOK)
	})
}
