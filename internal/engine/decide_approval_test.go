// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

const (
	diffA = "v1:aaaa"
	diffB = "v1:bbbb"
)

func independent(s gen.Step) gen.Step {
	yes := true
	s.Agent.Independent = &yes
	return s
}

// judged is the part of the default workflow from Implement to the merge.
func judged() []gen.Step {
	return []gen.Step{
		agent("implement", o("implemented", "next")),
		limit(independent(agent("review", o("approved", "next"), o("approved_routine", "open_pr"), o("changes_requested", "implement"))), 5),
		limit(independent(agent("security", o("approved", "next"), o("changes_requested", "implement"))), 3),
		agent("open_pr", o("opened", "next"), o("needs_work", "implement")),
		check("ci", gen.WaitForCi, o("ok", "next"), o("failed", "implement")),
	}
}

// approvals walks a task through judged and collects the comments it gets.
type approvals struct {
	t     *testing.T
	task  engine.Task
	codes []string
	// change and commit are what the runner says about the branch after every
	// run. Empty, as an older runner leaves them.
	change, commit string
}

func newApprovals(t *testing.T) *approvals {
	tk := task("active", "implement", "running")
	url := "https://github.com/o/r/pull/1"
	tk.PullRequestURL, tk.RunnerID = &url, &theRun
	tk.Visits["implement"] = 1
	return &approvals{t: t, task: tk}
}

func (a *approvals) apply(c engine.Command) {
	a.t.Helper()
	ch := decide(a.t, a.task, judged(), c)
	a.task = ch.Task
	for _, n := range ch.Effects.Comments {
		if n.Kind == "system" {
			a.codes = append(a.codes, n.Code)
		}
	}
}

// run ends the run of the step the task stands on with an outcome and the
// identity of the diff.
func (a *approvals) run(step, outcome, identity string) {
	a.t.Helper()
	a.at(step, "waiting")
	a.task.StepStatus, a.task.CurrentRunID = sp("running"), &theRun
	c := cmd(engine.CmdOutcome)
	c.Outcome, c.DiffIdentity = outcome, identity
	c.ChangeIdentity, c.PushedCommit = a.change, a.commit
	a.apply(c)
}

func (a *approvals) at(step, status string) {
	a.t.Helper()
	got, gotStatus := "", ""
	if a.task.StepKey != nil {
		got = *a.task.StepKey
	}
	if a.task.StepStatus != nil {
		gotStatus = *a.task.StepStatus
	}
	// The first run of a walk is running already.
	if got != step || (gotStatus != status && gotStatus != "running") {
		a.t.Fatalf("the task stands on %q (%q), want %q (%q)", got, gotStatus, step, status)
	}
}

func (a *approvals) count(code string) int {
	n := 0
	for _, c := range a.codes {
		if c == code {
			n++
		}
	}
	return n
}

// passed walks to the Open PR step with both approvals for diffA.
func passed(t *testing.T) *approvals {
	t.Helper()
	a := newApprovals(t)
	a.run("implement", "implemented", diffA)
	a.run("review", "approved", diffA)
	a.run("security", "approved", diffA)
	a.at("open_pr", "waiting")
	return a
}

// Three rounds that only catch up with the default branch stay below the limit
// of three visits of Security.
func TestCatchUpRoundsKeepTheApprovals(t *testing.T) {
	t.Parallel()
	a := passed(t)
	for range 3 {
		a.run("open_pr", "needs_work", diffA)
		a.run("implement", "implemented", diffA)
		a.at("open_pr", "waiting")
	}
	a.run("open_pr", "opened", diffA)
	a.at("ci", "checking")
	if a.task.Visits["review"] != 1 || a.task.Visits["security"] != 1 {
		t.Errorf("visits = %v, want one of review and security", a.task.Visits)
	}
	if got := a.count(engine.CodeApprovalKept); got != 6 {
		t.Errorf("approval_kept comments = %d, want 6", got)
	}
}

func TestAReviewRunsAgain(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		// approved is the identity the reviews saw, after that of the fix.
		approved, after string
	}{
		{"another diff", diffA, diffB},
		{"no identity of the last run", diffA, ""},
		{"no identity when the reviews approved", "", diffA},
		{"no identity at all", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := newApprovals(t)
			a.run("implement", "implemented", tt.approved)
			a.run("review", "approved", tt.approved)
			a.run("security", "approved", tt.approved)
			a.run("open_pr", "needs_work", tt.approved)
			a.run("implement", "implemented", tt.after)
			a.at("review", "waiting")
			if a.task.Visits["review"] != 2 || a.count(engine.CodeApprovalKept) != 0 {
				t.Errorf("visits = %v, comments = %v", a.task.Visits, a.codes)
			}
		})
	}
}

func TestChangesRequestedClearsTheApproval(t *testing.T) {
	t.Parallel()
	a := passed(t)
	a.run("open_pr", "needs_work", diffA)
	a.run("implement", "implemented", diffB)
	a.run("review", "changes_requested", diffB)
	if _, ok := a.task.Approvals["review"]; ok {
		t.Error("the approval of review stays")
	}
	a.run("implement", "implemented", diffA)
	a.at("review", "waiting")
}

// Security asked for changes and the fix changed nothing by hand: Review keeps
// its approval and Security judges again.
func TestOnlyTheStepThatApprovedIsSkipped(t *testing.T) {
	t.Parallel()
	a := newApprovals(t)
	a.run("implement", "implemented", diffA)
	a.run("review", "approved", diffA)
	a.run("security", "changes_requested", diffA)
	a.run("implement", "implemented", diffA)
	a.at("security", "waiting")
}

func TestAPersonCanAlwaysAskForANewReview(t *testing.T) {
	t.Parallel()
	for _, kind := range []engine.CommandKind{engine.CmdMove, engine.CmdRetry} {
		t.Run(string(kind), func(t *testing.T) {
			a := passed(t)
			a.task.State, a.task.StepKey, a.task.StepStatus = "needs_attention", sp("review"), nil
			c := cmd(kind)
			c.StepKey = "review"
			a.apply(c)
			a.at("review", "waiting")
			if _, ok := a.task.Approvals["review"]; ok {
				t.Error("the approval stays after a person asked for a review")
			}
		})
	}
}

func TestADiffThatChangedAfterTheApprovalIsReviewedAgain(t *testing.T) {
	t.Parallel()
	for name, identity := range map[string]string{"another diff": diffB, "no identity": ""} {
		t.Run(name, func(t *testing.T) {
			a := passed(t)
			a.run("open_pr", "opened", identity)
			a.at("review", "waiting")
			if a.task.Visits["review"] != 1 || a.count(engine.CodeApprovalOutdated) != 1 || len(a.task.Approvals) != 0 {
				t.Errorf("visits = %v, comments = %v, approvals = %v", a.task.Visits, a.codes, a.task.Approvals)
			}
			a.run("review", "approved", identity)
			a.run("security", "approved", identity)
			a.run("open_pr", "opened", identity)
			a.at("ci", "checking")
		})
	}
}

// The run of Review had no identity, so only Security holds an approval. A
// change after it goes back to Review all the same.
func TestAChangedDiffGoesBackToTheFirstJudgingStep(t *testing.T) {
	t.Parallel()
	a := newApprovals(t)
	a.run("implement", "implemented", diffA)
	a.run("review", "approved", "")
	a.run("security", "approved", diffA)
	a.run("open_pr", "opened", diffB)
	a.at("review", "waiting")
}

// A workflow that changed may no longer have the outcome the step gave.
func TestAnApprovalWithAnUnknownOutcomeIsNotKept(t *testing.T) {
	t.Parallel()
	a := passed(t)
	a.task.Approvals["review"] = engine.Approval{Identity: diffA, Outcome: "lgtm"}
	a.run("open_pr", "needs_work", diffA)
	a.run("implement", "implemented", diffA)
	a.at("review", "waiting")
}

func TestAutomaticReturnKeepsTheJudgingVisit(t *testing.T) {
	t.Parallel()
	a := newApprovals(t)
	a.run("implement", "implemented", diffA)
	a.apply(engine.Command{Kind: engine.CmdPreReview, Outcome: "changes_requested", Comment: "tips"})
	a.at("implement", "waiting")
	if len(a.codes) != 1 || a.codes[0] != engine.CodePreReview {
		t.Fatal(a.codes)
	}
	a.run("implement", "implemented", diffB)
	a.at("review", "waiting")
	if a.task.Visits["implement"] != 1 || a.task.Visits["review"] != 1 {
		t.Fatal(a.task.Visits)
	}
}

func TestAutomaticReturnUsesUniqueEffectiveRoute(t *testing.T) {
	t.Parallel()
	skip := true
	steps := []gen.Step{agent("triage"), agent("mend"), independent(agent("inspect", o("repair", "triage"), o("pass", "done")))}
	steps[0].SkipForUserTasks = &skip
	tk := task("active", "inspect", "waiting")
	tk.CreatedBy = "user"
	c := cmd(engine.CmdPreReview)
	c.Outcome = "repair"
	ch := decide(t, tk, steps, c)
	if ch.Task.StepKey == nil || *ch.Task.StepKey != "mend" {
		t.Fatal(ch.Task.StepKey)
	}
	for _, outcomes := range [][]gen.Outcome{{o("pass", "done")}, {o("repair", "mend"), o("second", "triage")}} {
		steps[2].Outcomes = outcomes
		if _, err := engine.Decide(tk, steps, c); err == nil {
			t.Fatal("accepted a missing or ambiguous route")
		}
	}
}

func TestAutomaticReturnInBothWorkflows(t *testing.T) {
	t.Parallel()
	builtins, err := workflow.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	for _, flow := range builtins {
		if flow.Name != workflow.DefaultWorkflowName && flow.Name != workflow.WaitForMergeWorkflowName {
			continue
		}
		t.Run(flow.Name, func(t *testing.T) {
			for _, key := range []string{"review", "security"} {
				tk := task("active", key, "waiting")
				c := cmd(engine.CmdPreReview)
				c.Outcome = "changes_requested"
				ch := decide(t, tk, flow.Steps, c)
				if ch.Task.StepKey == nil || *ch.Task.StepKey != "implement" {
					t.Fatal(key, ch.Task.StepKey)
				}
			}
		})
	}
}

func TestAutomaticReturnPreservesExemptVisitAtLimit(t *testing.T) {
	t.Parallel()
	a := newApprovals(t)
	a.task.ConflictRound = "ci"
	a.task.Visits["review"] = 5
	a.run("implement", "implemented", diffA)
	a.apply(engine.Command{Kind: engine.CmdPreReview, Outcome: "changes_requested", Comment: "tips"})
	a.run("implement", "implemented", diffB)
	a.at("review", "waiting")
	if a.task.ConflictRound != "ci" || a.task.Visits["review"] != 5 {
		t.Fatal(a.task.ConflictRound, a.task.Visits)
	}
}

// routine walks to Open PR after Review approved identity through the outcome
// that leads past Security, which approved diffA.
func routine(t *testing.T, identity string) *approvals {
	t.Helper()
	a := newApprovals(t)
	a.commit = "c1"
	a.run("implement", "implemented", diffA)
	a.run("review", "approved", diffA)
	a.run("security", "approved", diffA)
	a.run("open_pr", "needs_work", diffA)
	a.commit = "c2"
	a.run("implement", "implemented", diffB)
	a.run("review", "approved_routine", identity)
	a.at("open_pr", "waiting")
	return a
}

func TestABypassedStepDoesNotOutdateTheDiff(t *testing.T) {
	t.Parallel()
	a := routine(t, diffB)
	if _, ok := a.task.Approvals["security"]; ok {
		t.Error("the approval of security for the older diff stays")
	}
	if got := a.task.Reviewed["security"].Commit; got != "c1" {
		t.Errorf("security reviewed %q, want c1", got)
	}
	a.run("open_pr", "opened", diffB)
	a.at("ci", "checking")
	if got := a.count(engine.CodeApprovalOutdated); got != 0 {
		t.Errorf("approval_outdated comments = %d, want 0", got)
	}
}

func TestADiffThatChangedAfterABypassIsReviewedAgain(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, approved, after string }{
		{"another diff", diffB, "v1:cccc"},
		{"the diff the bypassed step approved", diffB, diffA},
		{"no identity after the bypass", diffB, ""},
		{"no identity of the bypassing review", "", diffB},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := routine(t, tt.approved)
			a.run("open_pr", "opened", tt.after)
			a.at("review", "waiting")
			if got := a.count(engine.CodeApprovalOutdated); got != 1 {
				t.Errorf("approval_outdated comments = %d, want 1", got)
			}
		})
	}
}

// Nothing counts as approved by the bypassed step: the normal route runs it.
func TestABypassedStepRunsOnTheNormalRoute(t *testing.T) {
	t.Parallel()
	a := routine(t, diffB)
	a.task.State, a.task.StepStatus = "needs_attention", nil
	c := cmd(engine.CmdMove)
	c.StepKey = "review"
	a.apply(c)
	a.run("review", "approved", diffB)
	a.at("security", "waiting")
}

// A bypassed step that approved this very diff keeps its approval.
func TestABypassKeepsAnApprovalOfTheSameDiff(t *testing.T) {
	t.Parallel()
	a := passed(t)
	c := cmd(engine.CmdMove)
	c.StepKey = "review"
	a.task.State, a.task.StepStatus = "needs_attention", nil
	a.apply(c)
	a.run("review", "approved_routine", diffA)
	if got := a.task.Approvals["security"].Identity; got != diffA {
		t.Errorf("identity = %q, want %q", got, diffA)
	}
	a.run("open_pr", "opened", diffA)
	a.at("ci", "checking")
}
