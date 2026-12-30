// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// askedResult is a research result with a choice question whose body is longer
// than the comment of the answers quotes.
func askedResult(t *testing.T, body string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"outcome": "questions", "comment": "One question.",
		"questions": []map[string]any{{
			"id": "q1", "title": "The cursor", "body": body, "kind": "single",
			"options": []map[string]any{
				{"label": "The id", "description": "Stable when a name changes."},
				{"label": "The name", "description": "Follows the order of the list."},
			},
			"recommended_options": []string{"The id"}, "recommended": "A name can change between two pages.",
		}},
	})
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	return string(b)
}

func TestBriefHoldsTheQuestionsOfAnsweredRounds(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	body := strings.Repeat("The list is sorted by name. ", 20) + "Which value is the cursor?"
	answer := map[string]any{
		"outcome": "answered",
		"answers": []map[string]any{{"question_id": "q1", "selected": []string{"The name"}}},
	}

	w.settle()
	w.agentStep("research", askedResult(t, body))
	w.at("answers", "waiting_for_person")
	asked := func() int {
		t.Helper()
		rows, err := sqlcgen.New(w.e.pool).ListAnsweredQuestions(t.Context(), w.task)
		if err != nil {
			t.Fatalf("ListAnsweredQuestions: %v", err)
		}
		return len(rows)
	}
	if n := asked(); n != 0 {
		t.Errorf("an open request gives %d questions", n)
	}
	// The defer cancels the request. The activation asks the same again.
	for _, action := range []string{"defer", "activate"} {
		if res := w.e.do(http.MethodPost, "/tasks/"+w.task.String()+"/"+action, nil); res.Code != http.StatusOK {
			t.Fatalf("%s: %d", action, res.Code)
		}
	}
	w.at("answers", "waiting_for_person")
	if n := asked(); n != 0 {
		t.Errorf("a canceled request gives %d questions", n)
	}
	w.respond(answer)

	briefHolds := func(step string) {
		t.Helper()
		start := w.e.hub.lastStart(t)
		if start.StepKey != step {
			t.Fatalf("the last run is of step %q, want %q", start.StepKey, step)
		}
		for _, want := range []string{
			"# Questions behind the answers", "Question 1 (q1), single:", "The cursor", body,
			"- The id: Stable when a name changes.", "- The name: Follows the order of the list.",
			"Recommended: The id", "Reason: A name can change between two pages.", "Answer: The name",
		} {
			if !strings.Contains(start.Brief, want) {
				t.Errorf("the brief of %s lacks %q:\n%s", step, want, start.Brief)
			}
		}
		if n := strings.Count(start.Brief, "Round answered "); n != 1 {
			t.Errorf("the brief of %s has %d rounds, want 1", step, n)
		}
	}
	w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"## Plan"}`)
	briefHolds("plan")
	w.respond(map[string]any{"outcome": "approve"})
	w.settle()
	w.agentStep("implement", okResult("implemented"))
	briefHolds("implement")
}
