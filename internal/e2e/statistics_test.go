// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// A review sends the task back for a conflict: the brief asked for the reason,
// and the rounds and the statistics of the command line tool name it.
func TestAReturnCarriesItsReasonIntoRoundsAndStatistics(t *testing.T) {
	w := newWorld(t, 2)
	w.useLegacyPublication()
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

func TestPreReviewBeforeJudge(t *testing.T) {
	w := newWorld(t, 2)
	w.useLegacyPublication()
	testutil.Git(t, w.bare, "branch", "integration", "main")
	if status, data := w.do(http.MethodPatch, "/projects/"+w.project.Id.String(), map[string]any{"default_branch": "integration"}); status != http.StatusOK {
		t.Fatalf("project: %d %s", status, data)
	}
	repairEntry := agentEntry{Mode: "numbered_gate", NoCommit: true, Result: result("implemented", "Unchanged.")}
	w.script(ok(result("no_questions", "Ready.")), ok(namedPlanResult),
		agentEntry{Mode: "gate_ok", Result: result("implemented", "Built.")}, repairEntry,
		agentEntry{Mode: "numbered_gate", NoCommit: true, Result: result("approved", "Reviewed.")},
		repairEntry, ok(result("approved", "Secure.")), ok(openedResult))
	task := w.newTask("Compare the branch")
	w.respond(w.waitAt(task.Id, "plan_approval", "waiting_for_person"), map[string]any{"outcome": "approve"})
	w.eventually("implementation started", func() bool { return w.starts() == 3 })
	write := func(dir, file, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other := t.TempDir()
	testutil.Git(t, other, "clone", "-b", "integration", w.bare, ".")
	write(other, "both.txt", "target")
	write(other, ".gitattributes", "*.sql windkraft-numbered\n")
	dir := filepath.Join(w.workDir, "tasks", task.Id.String(), "worktree")
	for n := range 300 {
		write(other, fmt.Sprintf("8_live%03d.sql", n), "live")
		write(dir, fmt.Sprintf("8_task%03d.sql", n), "task")
	}
	testutil.Git(t, other, "add", "both.txt", ".gitattributes", "*.sql")
	testutil.Git(t, other, "commit", "-m", "feat: change target")
	testutil.Git(t, other, "push", "origin", "integration")
	write(dir, "both.txt", "task")
	testutil.Git(t, dir, "add", "both.txt", "*.sql")
	write(w.agentDir, "gate", "")
	w.eventually("repair started", func() bool { return w.starts() >= 4 })
	repair := w.brief(4)
	for _, want := range []string{"Automatic return before", "both.txt", "8_live000.sql", "8_task000.sql", "sample", "integration", strings.TrimSpace(testutil.Git(t, w.bare, "rev-parse", "integration")), strings.TrimSpace(testutil.Git(t, w.bare, "rev-parse", "feat/some-change"))} {
		if !strings.Contains(repair, want) {
			t.Fatalf("missing %q in repair brief", want)
		}
	}
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatal(err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	sessions, err := c.ListSessions(t.Context(), windkraftcli.SessionFilter{TaskID: &task.Id}, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range sessions {
		if session.StepKey == "review" || session.StepKey == "security" {
			t.Fatal("judge already has a session")
		}
	}
	firstTip := strings.TrimSpace(testutil.Git(t, w.bare, "rev-parse", "integration"))
	write(w.agentDir, "gate-4", "")
	w.eventually("ordinary review of repeated tips", func() bool { return w.starts() >= 5 })
	if stepOf(w.task(task.Id)) != "review" {
		t.Fatal("unchanged repair did not reach review")
	}
	write(other, "both.txt", "new target")
	testutil.Git(t, other, "commit", "-am", "feat: update target")
	testutil.Git(t, other, "push", "origin", "integration")
	write(w.agentDir, "gate-5", "")
	w.eventually("new repair before security", func() bool { return w.starts() >= 6 })
	if stepOf(w.task(task.Id)) != "implement" || !strings.Contains(w.brief(6), strings.TrimSpace(testutil.Git(t, w.bare, "rev-parse", "integration"))) {
		t.Fatal("new target did not reach repair")
	}
	// Replaying the first pair at another judge must find the older comment.
	testutil.Git(t, w.bare, "update-ref", "refs/heads/integration", firstTip)
	write(w.agentDir, "gate-6", "")
	w.waitState(task.Id, "done")
	comments, err := c.ListComments(t.Context(), task.Id)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, note := range comments {
		if note.Code != nil && *note.Code == "pre_review_return" {
			count++
			if note.Kind != "system" || note.Outcome != nil || note.RunId != nil {
				t.Fatal("automatic return has agent metadata")
			}
		}
	}
	if count != 2 {
		t.Fatalf("automatic comments: %d", count)
	}
	stats, err := c.RunStatistics(t.Context(), windkraftcli.RunReport{Range: "90d"}, "", time.Now().Add(24*time.Hour))
	if err != nil || stats.Totals.AutomaticReturns == nil || *stats.Totals.AutomaticReturns != 2 || stats.Totals.Returns.Total != 0 {
		t.Fatalf("statistics %+v %v", stats.Totals, err)
	}
}

func TestPreReviewUnrelatedHistory(t *testing.T) {
	w := newWorld(t, 2)
	w.script(ok(result("no_questions", "Ready.")), ok(namedPlanResult),
		agentEntry{Mode: "gate_ok", Result: result("implemented", "Built.")},
		agentEntry{Mode: "numbered_gate", NoCommit: true, Result: result("approved", "Reviewed.")})
	task := w.newTask("Unrelated target history")
	w.respond(w.waitAt(task.Id, "plan_approval", "waiting_for_person"), map[string]any{"outcome": "approve"})
	w.eventually("implementation started", func() bool { return w.starts() == 3 })
	tree := strings.TrimSpace(testutil.Git(t, w.bare, "rev-parse", "main^{tree}"))
	root := strings.TrimSpace(testutil.Git(t, w.bare, "commit-tree", tree, "-m", "Independent root"))
	testutil.Git(t, w.bare, "update-ref", "refs/heads/main", root)
	if err := os.WriteFile(filepath.Join(w.agentDir, "gate"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.eventually("review started", func() bool { return w.starts() >= 4 })
	if stepOf(w.task(task.Id)) != "review" {
		t.Fatal("unrelated target blocked review")
	}
	for _, note := range w.comments(task.Id) {
		if note.Code != nil && *note.Code == "pre_review_return" {
			t.Fatal("unexpected repair")
		}
	}
}
