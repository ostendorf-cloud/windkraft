// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A full round with the real server and runner: two models answer, one point is
// disputed, both react and the last run writes the recommendation.
func TestRoundOfOpinionsWithADisputedPoint(t *testing.T) {
	w := newWorld(t, 1)
	// The task waits in the backlog, so only the round runs.
	task := post[gen.Task](w, "/tasks", map[string]any{"project_id": w.project.Id, "title": "Add a rate limit", "description": "Please.", "state": "backlog"}, http.StatusCreated)
	before := w.task(task.Id)

	reactions := `{"outcome":"reactions","comment":"c","reactions":[{"id":"p1","reaction":"disagree","reason":"Load differs."}]}`
	w.script(
		ok(result("opinion", "First view.")), ok(result("opinion", "Second view.")),
		ok(`{"outcome":"summary","comment":"c","agreed":[{"statement":"Answer 429.","opinions":[1,2]}],
			"disputed":[{"id":"p1","statement":"It needs a setting.","positions":[{"number":1,"position":"No."},{"number":2,"position":"Yes."}]}],
			"recommendation":"Do it.","decision":"Start now?"}`),
		ok(reactions), ok(reactions),
		ok(`{"outcome":"recommendation","comment":"c","recommendation":"Make it a setting.","decision":"Which number?"}`),
	)
	path := "/tasks/" + task.Id.String() + "/opinions"
	post[gen.OpinionRound](w, path, map[string]any{"models": []map[string]any{
		{"provider": "claude", "model": "opus"}, {"provider": "claude", "model": "sonnet"},
	}}, http.StatusCreated)

	var round gen.OpinionRound
	w.eventually("the round is done", func() bool {
		round = get[gen.OpinionRoundList](w, path).Items[0]
		return round.State != gen.OpinionRoundStateRunning
	})
	if round.State != gen.OpinionRoundStateDone || round.FailureDetail != nil || len(round.Disputed) != 1 || len(round.Agreed) != 1 ||
		round.Recommendation == nil || *round.Recommendation != "Make it a setting." {
		t.Fatalf("round = %+v", round)
	}
	for _, o := range round.Opinions {
		if o.State != gen.OpinionRunStateSucceeded || o.Text == nil || !strings.HasSuffix(*o.Text, "view.") || o.SessionId == nil {
			t.Errorf("opinion = %+v", o)
		}
	}
	if n := w.starts(); n != 6 {
		t.Errorf("%d runs started, want 6", n)
	}
	// The first two runs see only the task.
	if strings.Contains(w.brief(2), "First view.") {
		t.Error("a model got the answer of another one")
	}
	if after := w.task(task.Id); after.State != before.State || after.CurrentRunId != nil {
		t.Errorf("the task moved: %+v", after)
	}
}
