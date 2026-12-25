// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// A requested review runs on a real runner without a repository, stores its
// report with its own usage, and a finding becomes a task.
func TestAUsageReviewFromTheRequestToATask(t *testing.T) {
	w := newWorld(t, 1)
	report := `{"outcome":"report","comment":"One waste.","findings":[{"refs":["totals"],"title":"Large briefs","cause":"Every run reads the whole task.",` +
		`"proposal":{"kind":"other","title":"Shorten the briefs","text":"Leave out what a step does not need."}}]}`
	w.script(
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"no_questions","comment":"Nothing to ask."}`},
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"written","comment":"Written.","description":"## Goal\n\nPage the list."}`},
		ok(report),
	)
	var concept gen.Workflow
	for _, item := range get[gen.WorkflowList](w, "/workflows").Items {
		if item.Name == workflow.ConceptWorkflowName {
			concept = item
		}
	}
	created := post[gen.Task](w, "/tasks", map[string]any{
		"project_id": w.project.Id, "workflow_id": concept.Id, "title": "Page the list", "description": "An idea.",
	}, http.StatusCreated)
	w.waitAt(created.Id, "concept_approval", "waiting_for_person")
	// The fake agent reports no usage.
	w.exec(`UPDATE runs SET usage_requests = 1, usage_costed_requests = 1, usage_input_tokens = 1000, usage_output_tokens = 100,
		usage_cache_read_tokens = 0, usage_cache_creation_tokens = 0, usage_cost_micros = 1000 WHERE ended_at IS NOT NULL`)

	asked := post[gen.UsageReview](w, "/usage/reviews", map[string]any{}, http.StatusCreated)
	path := "/usage/reviews/" + asked.Id.String()
	var review gen.UsageReview
	w.eventually("the review ended", func() bool {
		review = get[gen.UsageReview](w, path)
		return review.State == gen.ReviewDone || review.State == gen.ReviewFailed
	})
	if review.State != gen.ReviewDone || len(review.Findings) != 1 || review.Usage.Runs != 1 || review.SessionId == nil {
		t.Fatalf("review = %+v", review)
	}
	if brief := w.brief(3); !strings.Contains(brief, `"totals"`) || strings.Contains(brief, "An idea.") {
		t.Errorf("brief = %s", brief)
	}
	task := post[gen.Task](w, path+"/findings/1/task", map[string]any{"project_id": w.project.Id, "state": "backlog"}, http.StatusCreated)
	if task.Title != "Shorten the briefs" || !strings.Contains(task.Description, "2200 tokens") {
		t.Errorf("task = %+v", task)
	}
	if len(w.remoteBranches()) != 0 {
		t.Errorf("branches = %v", w.remoteBranches())
	}
}
