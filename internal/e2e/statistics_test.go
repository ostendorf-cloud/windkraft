// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// A review sends the task back for a conflict: the brief asked for the reason,
// and the rounds and the statistics of the command line tool name it.
func TestAReturnCarriesItsReasonIntoRoundsAndStatistics(t *testing.T) {
	w := newWorld(t, 2)
	w.script(
		ok(result("no_questions", "Nothing to ask.")), ok(namedPlanResult),
		ok(result("implemented", "Built it.")),
		ok(`{"outcome":"changes_requested","comment":"Rebase it.","return_reason":"conflict"}`),
		ok(result("implemented", "Rebased.")), ok(result("approved", "Fine.")),
		ok(result("approved", "No findings.")), ok(openedResult),
	)
	task := w.newTask("Count me")
	w.respond(w.waitAt(task.Id, "plan_approval", "waiting_for_person"), map[string]any{"outcome": "approve"})
	w.waitState(task.Id, "done")

	// Only a step that can send back is asked for the reason.
	if strings.Contains(w.brief(3), "`return_reason`") || !strings.Contains(w.brief(4), "`return_reason`") {
		t.Errorf("the reason is asked of the wrong step:\n%s\n%s", w.brief(3), w.brief(4))
	}

	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")

	rounds, err := c.TaskRounds(t.Context(), task.Id)
	if err != nil || rounds.Rounds != 2 || len(rounds.Returns) != 1 {
		t.Fatalf("TaskRounds = %+v, %v", rounds, err)
	}
	if r := rounds.Returns[0]; r.Reason != gen.ReturnReasonConflict || r.StepKey != "review" || r.TargetStepKey != "implement" {
		t.Errorf("return = %+v", r)
	}

	// The server stamps with its clock, so the range ends a day ahead of it.
	now := time.Now().Add(24 * time.Hour)
	report := windkraftcli.RunReport{Range: "90d"}
	stats, err := c.RunStatistics(t.Context(), report, "", now)
	if err != nil {
		t.Fatalf("RunStatistics: %v", err)
	}
	if got := stats.Totals.Returns; got.Total != 1 || got.Conflict != 1 || got.Finding != 0 {
		t.Errorf("returns = %+v", got)
	}
	list, err := c.StatisticsTasks(t.Context(), report, "", windkraftcli.StatisticsList{Metric: "returned", Reason: "conflict"}, now)
	if err != nil || list.Total != 1 || len(list.Items) != 1 || list.Items[0].Id != task.Id {
		t.Errorf("StatisticsTasks = %+v, %v", list, err)
	}

	// A cancel takes a reason, no body and an empty one.
	for i, body := range []any{map[string]any{"reason": "duplicate"}, nil, map[string]any{}} {
		created := w.newTask("Not needed")
		got := post[gen.Task](w, "/tasks/"+created.Id.String()+"/cancel", body, http.StatusOK)
		if (got.CancelReason != nil) != (i == 0) || got.State != "canceled" {
			t.Errorf("cancel with %v: %s, %v", body, got.State, got.CancelReason)
		}
	}
}
