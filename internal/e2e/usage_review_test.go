// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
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

	// A known missing plugin crosses the threshold on the tenth run.
	now := w.clock.Now()
	summaryPath := "/usage/summary?from=" + now.AddDate(0, 0, -7).UTC().Format(time.RFC3339) + "&to=" + now.UTC().Format(time.RFC3339)
	seed := func(first, last int) {
		t.Helper()
		w.exec(`INSERT INTO runs (session_id,attempt,state,started_at,ended_at,account,plugins,reading_stats)
 SELECT (SELECT id FROM sessions WHERE task_id=$1 ORDER BY id LIMIT 1),n,'succeeded',$2,$2,'personal','[]',
 '{"expected":["example@market"],"available":[],"missing":["example@market"]}'
 FROM generate_series($3::int,$4::int) n`, created.Id, now.AddDate(0, 0, -1), first, last)
	}
	seed(2, 10)
	if got := get[gen.UsageSummary](w, summaryPath); len(got.Notices) != 0 {
		t.Fatalf("sparse %+v", got.Notices)
	}
	seed(11, 11)
	page := get[gen.UsageSummary](w, summaryPath)
	if len(page.Notices) != 1 || page.Notices[0].Affected != 10 {
		t.Fatalf("page %+v", page.Notices)
	}

	asked := post[gen.UsageReview](w, "/usage/reviews", map[string]any{}, http.StatusCreated)
	path := "/usage/reviews/" + asked.Id.String()
	var review gen.UsageReview
	w.eventually("the review ended", func() bool {
		review = get[gen.UsageReview](w, path)
		return review.State == gen.ReviewDone || review.State == gen.ReviewFailed
	})
	if review.FailureDetail != nil {
		t.Errorf("review failure: %s", *review.FailureDetail)
	}
	if review.Numbers == nil || review.Numbers.Summary == nil || review.Numbers.Summary.Runs != 12 || !reflect.DeepEqual(review.Numbers.Summary.Notices, page.Notices) {
		t.Errorf("missing completion costs: %+v", review.Numbers)
	}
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

func TestOnlyLiveUsageReviewCanRejectCodex(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(map[bool]string{false: "superseded", true: "current"}[live], func(t *testing.T) {
			w := newWorldOf(t, 1, gen.Codex)
			w.script(ok(questionsResult), agentEntry{Mode: "gate_ok", NoCommit: true})
			task := w.newTask("Usage sample")
			w.waitAt(task.Id, "answers", "waiting_for_person")
			w.exec(`UPDATE runs SET usage_requests=1, usage_costed_requests=1, usage_input_tokens=1000, usage_output_tokens=100,
 usage_cache_read_tokens=0, usage_cache_creation_tokens=0, usage_cost_micros=1000 WHERE ended_at IS NOT NULL`)
			review := post[gen.UsageReview](w, "/usage/reviews", map[string]any{}, http.StatusCreated)
			var run uuid.UUID
			w.eventually("review running", func() bool {
				return w.pool.QueryRow(t.Context(), "SELECT run_id FROM usage_reviews WHERE id=$1 AND state='running'", review.Id).Scan(&run) == nil
			})
			other := post[gen.RunnerWithToken](w, "/runners", map[string]any{
				"name": "another", "enabled": true, "read_access": true, "capacity": []map[string]any{{"agent_type": "codex", "slots": 1}},
			}, http.StatusCreated)
			w.exec("INSERT INTO provider_accounts (name,family,billing) VALUES ('second','openai','subscription')")
			if status, _ := w.do(http.MethodPut, "/provider-accounts/second/runners/"+w.runner.Id.String(), nil); status != http.StatusOK {
				t.Fatalf("attach peer: %d", status)
			}
			if !live {
				// Model a delayed finish while the review has already moved on.
				w.exec("UPDATE usage_reviews SET run_id=NULL,state='done' WHERE id=$1", review.Id)
			}
			if err := w.srv.app.Engine.Reports().RunFinished(t.Context(), run, engine.RunFinished{SignedOut: true}); err != nil {
				t.Fatal(err)
			}
			var out bool
			if err := w.pool.QueryRow(t.Context(), "SELECT sign_in_state='signed_out' FROM runner_capacities WHERE runner_id=$1 AND account='personal'", w.runner.Id).Scan(&out); err != nil || out != live {
				t.Fatalf("signed out = %v, %v", out, err)
			}
			for id, name := range map[uuid.UUID]string{w.runner.Id: "second", other.Runner.Id: "personal"} {
				var c engine.Candidate
				c.Account = &engine.AccountInfo{Name: name, Family: "openai", Billing: engine.BillingSubscription, PublicProjects: true}
				if err := w.pool.QueryRow(t.Context(), "SELECT sign_in_state FROM runner_capacities WHERE runner_id=$1 AND account=$2", id, name).Scan(&c.SignInState); err != nil || engine.Eligible(c) != "" {
					t.Errorf("peer %s lost eligibility (%s): %v", name, engine.Eligible(c), err)
				}
			}
		})
	}
}
