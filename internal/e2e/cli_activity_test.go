// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"testing"
	"time"

	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// TestATokenReadsTheActivity calls the server with an API token the way
// `windkraft activity` does: a task that waits for a plan approval is open and
// with the owner, and the other reports answer.
func TestATokenReadsTheActivity(t *testing.T) {
	w := newWorld(t, 2)
	w.script(
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"no_questions","comment":"Nothing to ask."}`},
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"planned","comment":"Plan ready.","description":"## Plan","branch":"feat/some-change"}`},
	)
	task := w.newTask("Count me")
	w.waitAt(task.Id, "plan_approval", "waiting_for_person")

	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")

	today, err := c.ActivityToday(t.Context(), "", "Europe/Berlin")
	if err != nil || today.Open != 1 || today.Waiting.Person != 1 {
		t.Fatalf("ActivityToday = %+v, %v", today, err)
	}
	now := time.Now()
	if got, err := c.TaskActivity(t.Context(), windkraftcli.RunReport{}, "", now); err != nil || len(got.Points) == 0 {
		t.Errorf("TaskActivity = %+v, %v", got, err)
	}
	if _, err := c.ResourceActivity(t.Context(), windkraftcli.RunReport{}, now); err != nil {
		t.Errorf("ResourceActivity: %v", err)
	}
	if got, err := c.LimitActivity(t.Context(), windkraftcli.RunReport{Range: "7d"}, "week", now); err != nil || got.Accounts == nil {
		t.Errorf("LimitActivity = %+v, %v", got, err)
	}
	if got, err := c.OrchestratorActivity(t.Context(), "", now); err != nil || len(got.Turns) != 3 || len(got.Decisions) == 0 {
		t.Errorf("OrchestratorActivity = %+v, %v", got, err)
	}
	if got, err := c.ActivityReading(t.Context(), "", now); err != nil || len(windkraftcli.FindingSentences(got.Findings)) == 0 {
		t.Errorf("ActivityReading = %+v, %v", got, err)
	}
}
