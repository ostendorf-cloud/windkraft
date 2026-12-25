// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// blockers returns the entries of what blocks runs as one line each.
func (e *env) blockers() []string {
	e.t.Helper()
	items := decode[gen.RunBlockerList](e.t, e.do(http.MethodGet, "/run-blockers", nil), http.StatusOK).Items
	out := []string{}
	for _, b := range items {
		parts := []string{string(b.Kind)}
		if b.Account != nil {
			parts = append(parts, *b.Account)
		}
		if b.RunnerName != nil {
			if b.RunnerId == nil || *b.RunnerId == uuid.Nil {
				e.t.Errorf("an entry names a runner without its id: %+v", b)
			}
			parts = append(parts, *b.RunnerName)
		}
		if b.AgentType != nil {
			parts = append(parts, string(*b.AgentType))
		}
		if b.NotReady != nil {
			parts = append(parts, string(b.NotReady.Cause), b.NotReady.Reason)
		}
		if b.Version != nil {
			parts = append(parts, *b.Version)
		}
		if b.Since != nil {
			parts = append(parts, b.Since.UTC().Format(time.RFC3339))
		}
		out = append(out, strings.Join(parts, " "))
	}
	return out
}

func TestRunBlockers(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	if got := e.blockers(); len(got) != 0 {
		t.Fatalf("without a runner: %v", got)
	}
	// Each runner has one account, so a later change of one does not touch the others.
	host := e.runnerWith("b-host", true, capacity{"claude", "claude-unknown", 1})
	old := e.runnerWith("c-old", true, capacity{"claude", "claude-api", 1})
	bare := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", map[string]any{
		"name": "a-bare", "enabled": true, "read_access": true,
		"capacity": []map[string]any{{"agent_type": "codex", "slots": 1}, {"agent_type": "opencode", "slots": 1}},
	}), http.StatusCreated).Runner.Id
	if got := e.blockers(); !slices.Equal(got, []string{"capacity_without_account a-bare codex", "capacity_without_account a-bare opencode"}) {
		t.Fatalf("subscription accounts = %v", got)
	}

	e.exec("UPDATE provider_accounts SET billing = 'unknown' WHERE name = 'claude-unknown'")
	e.exec("UPDATE provider_accounts SET billing = 'api' WHERE name = 'claude-api'")
	e.exec("UPDATE runners SET not_ready_cause = 'login', not_ready_reason = 'no login', not_ready_since = now() WHERE id = ANY($1)", []uuid.UUID{host, old})
	// An outdated runner cannot report its state, so it is not listed as not ready as well.
	e.exec("UPDATE runners SET outdated_since = now(), version = '0.5.0' WHERE id = $1", old)
	want := []string{
		"billing_unknown claude-unknown",
		"api_without_budget claude-api",
		"capacity_without_account a-bare codex",
		"capacity_without_account a-bare opencode",
		"runner_not_ready b-host login no login",
		"runner_outdated c-old 0.5.0",
	}
	if got := e.blockers(); !slices.Equal(got, want) {
		t.Fatalf("every kind:\n%v\nwant\n%v", got, want)
	}

	// A reported runner has one entry: outdated before not connected before not ready.
	t.Run("a runner that is not connected", func(t *testing.T) {
		const report = `UPDATE runners SET disconnected_since = $2, disconnected_reported_at = now(),
			disconnected_audience = 'person' WHERE id = ANY($1)`
		gone := e.runnerWith("d-gone", true, capacity{"claude", "claude-gone", 1}, capacity{"codex", "codex-gone", 1})
		since := time.Date(2026, 12, 25, 1, 30, 0, 0, time.UTC)
		e.exec(report, []uuid.UUID{host, old, gone}, since)
		want := []string{
			"billing_unknown claude-unknown",
			"api_without_budget claude-api",
			"capacity_without_account a-bare codex",
			"capacity_without_account a-bare opencode",
			"runner_disconnected b-host 2026-12-25T01:30:00Z",
			"runner_disconnected d-gone 2026-12-25T01:30:00Z",
			"runner_outdated c-old 0.5.0",
		}
		if got := e.blockers(); !slices.Equal(got, want) {
			t.Errorf("with runners that are not connected:\n%v\nwant\n%v", got, want)
		}
		e.exec("UPDATE runners SET disconnected_since = NULL")
		e.exec("UPDATE runners SET enabled = false WHERE id = $1", gone)
	})

	t.Run("a daily budget is enough", func(t *testing.T) {
		decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "claude-api", "daily_usd": 5}}), http.StatusOK)
		if got := e.blockers(); slices.Contains(got, "api_without_budget claude-api") || len(got) != len(want)-1 {
			t.Errorf("with a daily budget = %v", got)
		}
	})

	// What cannot start a run blocks none: a disabled runner, a deleted one and a capacity without
	// slots. Their accounts are then used by no runner.
	e.exec("UPDATE runners SET enabled = false WHERE id = $1", host)
	e.exec("UPDATE runner_capacities SET slots = 0 WHERE runner_id = $1", old)
	// Only a disabled runner can be deleted. It is enabled again after, so the delete alone counts.
	e.exec("UPDATE runners SET enabled = false WHERE id = $1", bare)
	if rec := e.do(http.MethodDelete, "/runners/"+bare.String(), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	e.exec("UPDATE runners SET enabled = true WHERE id = $1", bare)
	if got := e.blockers(); len(got) != 0 {
		t.Errorf("nothing can start a run, so nothing blocks: %v", got)
	}
}
