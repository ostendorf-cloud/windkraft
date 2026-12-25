// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// ignoreIDs leaves out the IDs a transition makes up.
var ignoreIDs = cmpopts.IgnoreFields(engine.RequestOpen{}, "ID")

// TestWholeChanges compares the complete change of the main paths: the task, the
// effects and the flag.
func TestWholeChanges(t *testing.T) {
	t.Parallel()
	runner := uuid.New()

	t.Run("start of a task of a person", func(t *testing.T) {
		tk := task("new", "", "")
		got := decide(t, tk, flow(), cmd(engine.CmdStart))
		want := task("active", "research", "waiting")
		want.ID, want.ProjectID = tk.ID, tk.ProjectID
		want.StepEntered = &now
		want.Visits = map[string]int{"research": 1}
		want.Failures = map[string]int{}
		if diff := cmp.Diff(engine.Change{Task: want, Changed: true}, got, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("change (-want +got):\n%s", diff)
		}
	})
	t.Run("cancel of a running task", func(t *testing.T) {
		tk := task("active", "implement", "running")
		tk.RunnerID = &runner
		got := decide(t, tk, flow(), cmd(engine.CmdCancel))
		want := task("canceled", "implement", "")
		want.ID, want.ProjectID = tk.ID, tk.ProjectID
		want.RunnerID = &runner
		want.CurrentRunID = nil
		run := theRun
		wantFx := engine.Effects{StopRun: &run, EndSessions: true, Cleanup: &runner, CleanupKept: true}
		if diff := cmp.Diff(engine.Change{Task: want, Effects: wantFx, Changed: true}, got, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("change (-want +got):\n%s", diff)
		}
	})
	t.Run("a result moves the task to a human step", func(t *testing.T) {
		tk := task("active", "plan", "running")
		c := cmd(engine.CmdOutcome)
		c.Outcome, c.Comment = "planned", "The plan."
		got := decide(t, tk, flow(), c)

		want := task("active", "plan_ok", "waiting_for_person")
		want.AttentionAudience = "person"
		want.ID, want.ProjectID = tk.ID, tk.ProjectID
		want.StepEntered = &now
		want.Visits = map[string]int{"plan_ok": 1}
		want.CurrentRunID = nil
		want.OpenRequestID = got.Task.OpenRequestID
		level := engine.LevelImportant
		want.AttentionLevel = &level
		wantFx := engine.Effects{
			Inbox: true,
			Comments: []engine.NewComment{{
				Kind: "result", StepKey: sp("plan"), StepName: sp("plan"), Outcome: sp("planned"), RunID: &theRun, Body: "The plan.",
			}},
			OpenRequest:  &engine.RequestOpen{StepKey: "plan_ok", Kind: "approval", Outcomes: []string{"approve", "reject"}},
			SetQuestions: &[]gen.Question{},
		}
		if diff := cmp.Diff(engine.Change{Task: want, Effects: wantFx, Changed: true}, got, cmpopts.EquateEmpty(), ignoreIDs); diff != "" {
			t.Errorf("change (-want +got):\n%s", diff)
		}
	})
	t.Run("defer of a task that waits for a run", func(t *testing.T) {
		tk := task("active", "plan", "waiting")
		got := decide(t, tk, flow(), cmd(engine.CmdDefer))
		want := task("backlog", "plan", "")
		want.ID, want.ProjectID = tk.ID, tk.ProjectID
		want.DeferredState, want.DeferredStepStatus = sp("active"), sp("waiting")
		if diff := cmp.Diff(engine.Change{Task: want, Changed: true}, got, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("change (-want +got):\n%s", diff)
		}
	})
}

// TestStaleReportsChangeNothing proves a result, a failure or a stop of a run
// that is not the current one, in every state, returns the task unchanged and
// no error, so the hub can acknowledge the frame.
func TestStaleReportsChangeNothing(t *testing.T) {
	t.Parallel()
	stale := uuid.New()
	states := map[string]engine.Task{
		"new":             task("new", "", ""),
		"backlog":         task("backlog", "plan", ""),
		"active waiting":  task("active", "plan", "waiting"),
		"active running":  task("active", "plan", "running"),
		"active person":   task("active", "plan_ok", "waiting_for_person"),
		"active checking": task("active", "ci", "checking"),
		"needs attention": task("needs_attention", "plan", ""),
		"done":            task("done", "plan", ""),
		"canceled":        task("canceled", "plan", ""),
	}
	for name, tk := range states {
		for _, kind := range []engine.CommandKind{engine.CmdOutcome, engine.CmdRunFailed, engine.CmdRunStopped, engine.CmdRunNotStarted} {
			t.Run(name+" "+string(kind), func(t *testing.T) {
				c := cmd(kind)
				c.RunID, c.CheckID, c.Outcome = &stale, &stale, "planned"
				ch := decide(t, tk, flow(), c)
				if ch.Changed || !cmp.Equal(ch.Task, tk.Clone(), cmpopts.EquateEmpty()) {
					t.Errorf("a stale %s changed the task: %+v", kind, ch)
				}
				c.Reason = engine.ReasonBriefTooLarge
				ch = decide(t, tk, flow(), c)
				if ch.Changed || !cmp.Equal(ch.Task, tk.Clone(), cmpopts.EquateEmpty()) {
					t.Errorf("a stale %s with a reason changed the task: %+v", kind, ch)
				}
			})
		}
	}
}

func TestOutcomeOnlyWhereItBelongs(t *testing.T) {
	t.Parallel()
	steps := flow()

	tests := []struct {
		name    string
		task    engine.Task
		outcome string
		want    bool
	}{
		{"an agent step while running", task("active", "plan", "running"), "planned", true},
		{"an agent step that only waits", task("active", "plan", "waiting"), "planned", false},
		{"a check step while checking", task("active", "ci", "checking"), "ok", true},
		{"a check step that waits for a runner", func() engine.Task { t := task("active", "ci", "checking"); t.PendingCheckID = nil; return t }(), "ok", false},
		{"a queue step while it waits", task("active", "ready", "waiting"), "go", true},
		{"a human step", task("active", "plan_ok", "waiting_for_person"), "approve", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := cmd(engine.CmdOutcome)
			c.Outcome = tt.outcome
			ch := decide(t, tt.task, steps, c)
			if ch.Changed != tt.want {
				t.Errorf("Changed = %v, want %v", ch.Changed, tt.want)
			}
		})
	}
	t.Run("a check result of another check is stale", func(t *testing.T) {
		c := cmd(engine.CmdOutcome)
		other := uuid.New()
		c.CheckID, c.Outcome = &other, "ok"
		if ch := decide(t, task("active", "ci", "checking"), steps, c); ch.Changed {
			t.Error("the result of another check moved the task")
		}
	})
}

func TestACommandThatChangesNothingWritesNothing(t *testing.T) {
	t.Parallel()
	ch := decide(t, task("active", "plan", "waiting"), flow(), cmd(engine.CmdWorkflowChanged))
	if ch.Changed {
		t.Errorf("Changed = true: %+v", ch)
	}
	ch = decide(t, task("active", "plan", "waiting"), flow(), cmd(engine.CmdDefer))
	if !ch.Changed {
		t.Error("a defer reports no change")
	}
}

func TestAChangedStepType(t *testing.T) {
	t.Parallel()

	t.Run("on a workflow change the task enters the step again", func(t *testing.T) {
		// The step plan_ok was an agent step that ran, and is a human step now.
		tk := task("active", "plan_ok", "running")
		ch := decide(t, tk, flow(), cmd(engine.CmdWorkflowChanged))
		at(t, ch, "plan_ok", "waiting_for_person")
		if ch.Effects.OpenRequest == nil || ch.Effects.StopRun == nil || len(ch.Effects.Comments) != 1 || ch.Effects.Comments[0].Code != engine.CodeStepChanged {
			t.Errorf("effects = %+v", ch.Effects)
		}
		if ch.Task.Visits["plan_ok"] != 0 {
			t.Error("entering the step again counted a visit")
		}
	})
	t.Run("on activate after a defer", func(t *testing.T) {
		tk := task("backlog", "ci", "")
		tk.DeferredState, tk.DeferredStepStatus = sp("active"), sp("waiting_for_person")
		ch := decide(t, tk, flow(), cmd(engine.CmdActivate))
		// ci is a check step now: it needs a pull request and a runner.
		if ch.Task.State != "needs_attention" || *ch.Task.AttentionReason != "check_error" {
			t.Errorf("task = %+v", ch.Task)
		}
		pr, runner := "https://github.com/o/r/pull/1", uuid.New()
		tk.PullRequestURL, tk.RunnerID = &pr, &runner
		ch = decide(t, tk, flow(), cmd(engine.CmdActivate))
		at(t, ch, "ci", "checking")
		if ch.Effects.OpenCheck == nil {
			t.Error("no check opened")
		}
	})
	t.Run("a removed entry step needs attention", func(t *testing.T) {
		tk := task("new", "", "")
		tk.EntryStepKey = sp("gone")
		ch := decide(t, tk, flow(), cmd(engine.CmdStart))
		if ch.Task.State != "needs_attention" || *ch.Task.AttentionReason != "step_missing" {
			t.Errorf("task = %+v", ch.Task)
		}
	})
}

func TestFailureCountClearsOnEntryAndSuccess(t *testing.T) {
	t.Parallel()

	t.Run("on success", func(t *testing.T) {
		tk := task("active", "implement", "running")
		tk.Failures["implement"] = 1
		c := cmd(engine.CmdOutcome)
		c.Outcome = "implemented"
		ch := decide(t, tk, flow(), c)
		if ch.Task.Failures["implement"] != 0 {
			t.Errorf("failures = %v", ch.Task.Failures)
		}
	})
	t.Run("when the step is entered again", func(t *testing.T) {
		tk := task("active", "review", "running")
		tk.Failures["implement"] = 1
		c := cmd(engine.CmdOutcome)
		c.Outcome = "changes_requested"
		ch := decide(t, tk, flow(), c)
		at(t, ch, "implement", "waiting")
		if ch.Task.Failures["implement"] != 0 {
			t.Errorf("failures = %v", ch.Task.Failures)
		}
	})
}

func TestRebindOnACheckStepWithoutARunner(t *testing.T) {
	t.Parallel()
	old, fresh := uuid.New(), uuid.New()
	pr := "https://github.com/o/r/pull/1"
	tk := task("needs_attention", "ci", "")
	tk.AttentionReason, tk.RunnerID, tk.PullRequestURL = sp("check_timeout"), &old, &pr

	ch := decide(t, tk, flow(), cmd(engine.CmdRebind))
	at(t, ch, "ci", "checking")
	if ch.Effects.OpenCheck != nil || ch.Task.RunnerID != nil || ch.Task.PendingCheckID != nil {
		t.Fatalf("the check opened before a runner was bound: %+v", ch)
	}

	// The scheduler binds a runner and opens the check.
	c := cmd(engine.CmdOpenCheck)
	c.RunnerID = &fresh
	open := decide(t, ch.Task, flow(), c)
	if open.Effects.OpenCheck == nil || open.Effects.OpenCheck.RunnerID != fresh || *open.Task.RunnerID != fresh || open.Task.PendingCheckID == nil {
		t.Errorf("open = %+v", open)
	}
	// A second try changes nothing.
	again := decide(t, open.Task, flow(), c)
	if again.Changed {
		t.Error("a second open changed the task")
	}
}

func TestRespondChecksInsideTheDecision(t *testing.T) {
	t.Parallel()
	req := uuid.New()
	tk := task("active", "plan_ok", "waiting_for_person")
	tk.OpenRequestID = &req

	try := func(outcome, comment string) error {
		c := cmd(engine.CmdRespond)
		c.Response = &engine.Response{RequestID: req, Outcome: outcome, Comment: comment}
		_, err := engine.Decide(tk, flow(), c)
		return err
	}
	if err := try("approve", ""); err != nil {
		t.Errorf("approve: %v", err)
	}
	if err := try("answered", ""); err == nil {
		t.Error("an outcome the step lacks was accepted")
	}
	if err := try("reject", ""); err == nil {
		t.Error("a reject without a comment was accepted")
	}
	if err := try("reject", " \n\t "); err == nil {
		t.Error("a reject with a blank comment was accepted")
	}
	if err := try("reject", "why"); err != nil {
		t.Errorf("reject with a comment: %v", err)
	}
}

func TestQuestionsAreDroppedWhenAnswered(t *testing.T) {
	t.Parallel()
	req := uuid.New()
	tk := task("active", "answers", "waiting_for_person")
	tk.OpenRequestID, tk.QuestionCount = &req, 2
	c := cmd(engine.CmdRespond)
	c.Response = &engine.Response{RequestID: req, Outcome: "answered"}
	ch := decide(t, tk, flow(), c)
	if ch.Effects.SetQuestions == nil || len(*ch.Effects.SetQuestions) != 0 || ch.Task.QuestionCount != 0 {
		t.Errorf("effects = %+v", ch.Effects)
	}
}

// skippedFlow has a step that tasks of people skip between a queue and an
// agent step, and between an agent step and an answers step.
func skippedFlow() []gen.Step {
	return []gen.Step{
		agent("research", o("questions", "next")),
		skip(agent("triage", o("judged", "next"))),
		skipNoQuestions(human("answers", gen.Answers, o("answered", "next"))),
		queue("ready", "next"),
		skip(agent("gate", o("ok", "next"))),
		agent("implement", o("implemented", "next")),
	}
}

func TestLookAheadSkipsStepsOfPeople(t *testing.T) {
	t.Parallel()

	t.Run("a queue before a skipped step still waits for the next agent step", func(t *testing.T) {
		tk := task("new", "", "")
		tk.EntryStepKey = sp("ready")
		ch := decide(t, tk, skippedFlow(), cmd(engine.CmdStart))
		at(t, ch, "ready", "waiting")
	})
	t.Run("the same task of an agent enters the skipped step", func(t *testing.T) {
		tk := task("new", "", "")
		tk.CreatedBy, tk.EntryStepKey = engine.CreatorAgent, sp("ready")
		ch := decide(t, tk, skippedFlow(), cmd(engine.CmdStart))
		at(t, ch, "ready", "waiting")
	})
	t.Run("kept questions look through the skipped step", func(t *testing.T) {
		steps := []gen.Step{agent("research", o("questions", "next")), skip(agent("triage", o("judged", "next"))), human("answers", gen.Answers, o("answered", "next"))}
		c := cmd(engine.CmdOutcome)
		c.Outcome, c.Questions = "questions", []gen.Question{{Id: "q1", Title: "t", Body: "b"}}
		ch := decide(t, task("active", "research", "running"), steps, c)
		at(t, ch, "answers", "waiting_for_person")
		if ch.Effects.SetQuestions == nil || len(*ch.Effects.SetQuestions) != 1 || !ch.Effects.OpenRequest.WithQuestions {
			t.Errorf("effects = %+v", ch.Effects)
		}
	})
}

func TestMoveRetryAndActivateOntoASkippedStep(t *testing.T) {
	t.Parallel()
	steps := flow() // triage and triage_ok are skipped for people

	t.Run("move", func(t *testing.T) {
		tk := task("needs_attention", "plan", "")
		c := cmd(engine.CmdMove)
		c.StepKey = "triage"
		ch := decide(t, tk, steps, c)
		at(t, ch, "research", "waiting")
		if ch.Task.Visits["triage"] != 0 {
			t.Error("a skipped step counted a visit")
		}
	})
	t.Run("retry", func(t *testing.T) {
		tk := task("needs_attention", "triage", "")
		ch := decide(t, tk, steps, cmd(engine.CmdRetry))
		at(t, ch, "research", "waiting")
	})
	t.Run("activate after a type change", func(t *testing.T) {
		tk := task("backlog", "triage_ok", "")
		tk.DeferredState, tk.DeferredStepStatus = sp("active"), sp("waiting")
		ch := decide(t, tk, steps, cmd(engine.CmdActivate))
		at(t, ch, "research", "waiting")
	})
	t.Run("the same moves for a task of an agent enter the step", func(t *testing.T) {
		tk := task("needs_attention", "plan", "")
		tk.CreatedBy = engine.CreatorAgent
		c := cmd(engine.CmdMove)
		c.StepKey = "triage"
		ch := decide(t, tk, steps, c)
		at(t, ch, "triage", "waiting")
	})
}

func TestSystemCommentsCarryACode(t *testing.T) {
	t.Parallel()

	failed := cmd(engine.CmdRunFailed)
	failed.Detail = "exit code 1"
	ch := decide(t, task("active", "implement", "running"), flow(), failed)
	if len(ch.Effects.Comments) != 1 || ch.Effects.Comments[0].Kind != "system" || ch.Effects.Comments[0].Code != engine.CodeRunRepeated || ch.Effects.Comments[0].Body != "exit code 1" {
		t.Errorf("comments = %+v", ch.Effects.Comments)
	}
	attention := cmd(engine.CmdAttention)
	attention.Reason, attention.Detail = "stopped", "A person stopped the run."
	ch = decide(t, task("active", "implement", "running"), flow(), attention)
	if ch.Effects.Comments[0].Code != "needs_attention.stopped" {
		t.Errorf("code = %q", ch.Effects.Comments[0].Code)
	}
}
