// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"strconv"
	"testing"

	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// TestATokenAcknowledgesAFinishedTask calls the server with an API token the
// way the command windkraft does: a task that finished is listed as not seen,
// acknowledging it takes it off the list, and a second acknowledge is fine.
func TestATokenAcknowledgesAFinishedTask(t *testing.T) {
	w := newWorld(t, 2)
	w.useLegacyPublication()
	noQuestions := `{"outcome":"no_questions","comment":"Nothing to ask."}`
	planned := `{"outcome":"planned","comment":"Plan ready.","description":"## Plan\n\n1. Do it.","branch":"feat/some-change"}`
	w.script(
		agentEntry{Mode: "ok_no_commit", Result: noQuestions}, agentEntry{Mode: "ok_no_commit", Result: planned},
		ok(result("implemented", "Built it.")), ok(result("approved", "Fine.")),
		ok(result("approved", "No findings.")), ok(openedResult),
	)
	task := w.newTask("Finish me")
	w.respond(w.waitAt(task.Id, "plan_approval", "waiting_for_person"), map[string]any{"outcome": "approve"})
	w.waitState(task.Id, "done")

	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")

	items, total, err := c.ListInboxDone(t.Context(), 10)
	if err != nil || total != 1 || len(items) != 1 || items[0].Task.Id != task.Id {
		t.Fatalf("ListInboxDone = %+v, %d, %v", items, total, err)
	}
	found, err := c.FindTask(t.Context(), "#"+strconv.Itoa(task.Number))
	if err != nil || found.Id != task.Id {
		t.Fatalf("FindTask = %+v, %v", found, err)
	}
	if err := c.AcknowledgeTask(t.Context(), found.Id); err != nil {
		t.Fatalf("AcknowledgeTask: %v", err)
	}
	if items, total, err := c.ListInboxDone(t.Context(), 10); err != nil || total != 0 || len(items) != 0 {
		t.Errorf("after the acknowledge: %+v, %d, %v", items, total, err)
	}
	if err := c.AcknowledgeTask(t.Context(), found.Id); err != nil {
		t.Errorf("a second acknowledge: %v", err)
	}
	if err := c.AcknowledgeAllInboxDone(t.Context()); err != nil {
		t.Errorf("AcknowledgeAllInboxDone: %v", err)
	}
}
