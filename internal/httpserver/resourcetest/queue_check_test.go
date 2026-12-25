// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A task that lost its deleted runner on a queue step leaves it for a check
// step, and the scheduler binds another runner.
func TestAQueueStepBeforeACheckStepNeedsNoRunner(t *testing.T) {
	t.Parallel()
	e, _ := newDeleteEnv(t)
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "gated", "steps": []map[string]any{
		agentStep("build"),
		{"key": "hold", "name": "Hold", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "next"}}},
		{
			"key": "ci", "name": "CI", "type": "check", "check": map[string]any{"action": "wait_for_ci"},
			"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "build"}},
		},
	}}), http.StatusCreated)
	project := e.project("shop", w.Id)
	first := e.runnerOf("r1", "a", 1, true)
	dependency := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": project.Id, "title": "comes first", "state": "backlog",
	}), http.StatusCreated)
	task := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": project.Id, "title": "waits", "blocked_by": []uuid.UUID{dependency.Id},
	}), http.StatusCreated)
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/7"}`)
	if got := e.getTask(task.Id); got.StepKey == nil || *got.StepKey != "hold" {
		t.Fatalf("the task stands on %v, want hold", got.StepKey)
	}

	e.disableRunner(first)
	if rec := e.do(http.MethodDelete, runnerPath(first)+"?discard_unpushed=true", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	second := e.runnerOf("r2", "b", 1, true)
	decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"blocked_by": []uuid.UUID{}}), http.StatusOK)
	e.tick()

	got := e.getTask(task.Id)
	if state, status := e.state(task.Id); state != "active" || status != "checking" || got.StepKey == nil || *got.StepKey != "ci" {
		t.Fatalf("task = %s/%s on %v, reason %v", state, status, got.StepKey, got.AttentionReason)
	}
	if bound := e.runnerOfTask(task.Id); bound == nil || *bound != second {
		t.Errorf("bound to %v, want %s", bound, second)
	}
	if len(e.hub.checks) != 1 || e.hub.checks[0].TaskID != task.Id {
		t.Errorf("checks = %+v", e.hub.checks)
	}
}
