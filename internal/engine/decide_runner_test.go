// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func TestRunnerDeletedTakesTheRunnerFromATask(t *testing.T) {
	t.Parallel()
	request := uuid.New()
	for _, tc := range []struct {
		name                string
		state, step, status string
		readAccess, atRisk  bool
		wantState           string
		wantCode            string
	}{
		{"waits for a run", "active", "plan", "waiting", true, false, "active", engine.CodeRunnerDeleted},
		{"waits in a queue", "active", "ready", "waiting", true, false, "active", engine.CodeRunnerDeleted},
		{"waits for a person", "active", "plan_ok", "waiting_for_person", true, false, "active", engine.CodeRunnerDeleted},
		{"waits for a run, commits at risk", "active", "plan", "waiting", true, true, "needs_attention", ""},
		{"waits for a person, commits at risk", "active", "plan_ok", "waiting_for_person", true, true, "needs_attention", ""},
		{"no read access", "active", "plan", "waiting", false, false, "needs_attention", ""},
		{"in a check", "active", "ci", "checking", true, false, "needs_attention", ""},
		{"needs attention", "needs_attention", "plan", "", false, true, "needs_attention", engine.CodeRunnerDeleted},
		{"backlog", "backlog", "plan", "", false, true, "backlog", engine.CodeRunnerDeleted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runner := uuid.New()
			tk := task(tc.state, tc.step, tc.status)
			tk.RunnerID = &runner
			if tc.status == "waiting_for_person" {
				tk.OpenRequestID = &request
			}
			c := cmd(engine.CmdRunnerDeleted)
			c.RunnerID, c.ReadAccess, c.CommitsAtRisk = &runner, tc.readAccess, tc.atRisk
			got := decide(t, tk, flow(), c)
			if got.Task.RunnerID != nil || got.Task.State != tc.wantState || got.Effects.Cleanup != nil {
				t.Fatalf("change = %+v", got)
			}
			if tc.wantCode != "" {
				if len(got.Effects.Comments) != 1 || got.Effects.Comments[0].Code != tc.wantCode || got.Effects.CloseRequest != nil {
					t.Errorf("effects = %+v", got.Effects)
				}
				return
			}
			if got.Task.AttentionReason == nil || *got.Task.AttentionReason != engine.ReasonRunnerLost ||
				!strings.Contains(*got.Task.AttentionDetail, "was deleted") {
				t.Errorf("task = %+v", got.Task)
			}
		})
	}
}

func TestRunnerDeletedLeavesOtherTasksAlone(t *testing.T) {
	t.Parallel()
	runner, other := uuid.New(), uuid.New()
	done := task("done", "", "")
	done.RunnerID = &runner
	rebound := task("active", "plan", "waiting")
	rebound.RunnerID = &other
	for _, tk := range []engine.Task{done, rebound, task("active", "plan", "waiting")} {
		c := cmd(engine.CmdRunnerDeleted)
		c.RunnerID = &runner
		if got := decide(t, tk, flow(), c); got.Changed {
			t.Errorf("changed: %+v", got)
		}
	}
}

// A task that lost its deleted runner has none when it reaches a check step:
// the scheduler binds one.
func TestATaskWithoutARunnerEntersACheckStep(t *testing.T) {
	t.Parallel()
	url := sp("https://github.com/example/shop/pull/1")
	request := uuid.New()

	waiting := task("active", "release", "waiting_for_person")
	waiting.OpenRequestID = &request
	answer := cmd(engine.CmdRespond)
	answer.Response = &engine.Response{RequestID: request, Outcome: "done"}
	steps := append([]gen.Step{human("release", gen.Action, o("done", "ci"))}, flow()...)

	retry := task("needs_attention", "ci", "")
	move := task("needs_attention", "plan", "")
	moveTo := cmd(engine.CmdMove)
	moveTo.StepKey = "ci"
	backlog := task("backlog", "ci", "")
	backlog.DeferredState, backlog.DeferredStepStatus = sp("active"), sp("checking")

	started := task("new", "", "")
	started.EntryStepKey = sp("ci")
	changed := task("active", "ci", "waiting")

	// The task waits on a queue step for a dependency when it loses its runner.
	gated := []gen.Step{queue("hold", "ci"), check("ci", gen.WaitForCi, o("ok", "done"), o("failed", "done"))}
	runner := uuid.New()
	held := task("active", "hold", "waiting")
	held.RunnerID, held.Dependencies = &runner, []engine.Dependency{{Number: 3}}
	lost := cmd(engine.CmdRunnerDeleted)
	lost.RunnerID, lost.ReadAccess = &runner, true
	released := decide(t, held, gated, lost).Task
	released.Dependencies, released.PullRequestURL = nil, url
	leave := cmd(engine.CmdOutcome)
	leave.Outcome = "go"
	ch := decide(t, released, gated, leave)
	at(t, ch, "ci", "checking")
	if ch.Effects.OpenCheck != nil {
		t.Errorf("the queue opened a check without a runner: %+v", ch.Effects)
	}

	for name, tc := range map[string]struct {
		task engine.Task
		cmd  engine.Command
	}{
		"answer":     {waiting, answer},
		"retry":      {retry, cmd(engine.CmdRetry)},
		"move":       {move, moveTo},
		"activation": {backlog, cmd(engine.CmdActivate)},
		"start":      {started, cmd(engine.CmdStart)},
		"workflow":   {changed, cmd(engine.CmdWorkflowChanged)},
	} {
		tc.task.PullRequestURL = url
		got := decide(t, tc.task, steps, tc.cmd)
		if got.Task.State != "active" || got.Task.StepStatus == nil || *got.Task.StepStatus != "checking" || got.Effects.OpenCheck != nil {
			t.Errorf("%s: task = %+v", name, got.Task)
		}
	}
}
