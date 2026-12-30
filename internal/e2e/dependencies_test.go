// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A task of one project waits on the queue step for a task of another, starts
// by itself when that one is done, and its brief names it.
func TestATaskWaitsForATaskOfAnotherProject(t *testing.T) {
	w := newWorld(t, 2)
	w.useLegacyPublication()
	noQuestions := `{"outcome":"no_questions","comment":"Nothing to ask."}`
	rest := []agentEntry{
		ok(result("implemented", "Built it.")), ok(result("approved", "Fine.")),
		ok(result("approved", "No findings.")), ok(openedResult),
	}
	w.script(agentEntry{Mode: "ok_no_commit", Result: noQuestions}, agentEntry{Mode: "ok_no_commit", Result: namedPlanResult})

	lib := post[gen.Project](w, "/projects", map[string]any{"name": "lib", "repository_url": repoURL, "workflow_id": w.project.WorkflowId}, http.StatusCreated)
	a := post[gen.Task](w, "/tasks", map[string]any{"project_id": lib.Id, "title": "Change the library", "state": "backlog", "entry_step_key": "ready"}, http.StatusCreated)
	b := post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "title": "Use the library", "blocked_by": []uuid.UUID{a.Id}}, http.StatusCreated)

	got := w.waitAt(b.Id, "plan_approval", "waiting_for_person")
	w.respond(got, map[string]any{"outcome": "approve"})
	w.waitAt(b.Id, "ready", "waiting")
	if n := w.starts(); n != 2 {
		t.Fatalf("a held task started an agent: %d starts", n)
	}

	w.script(rest...)
	post[gen.Task](w, "/tasks/"+a.Id.String()+"/activate", nil, http.StatusOK)
	w.waitState(a.Id, "done")
	w.script(rest...)
	w.waitState(b.Id, "done")

	// Starts 3 to 6 are those of A, start 7 is Implement of B.
	brief := w.brief(7)
	for _, want := range []string{"# Tasks this task depends on", fmt.Sprintf("Task %d <<<Change the library>>>: done, %s", a.Number, pullRequest)} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief of B lacks %q:\n%s", want, brief)
		}
	}
}
