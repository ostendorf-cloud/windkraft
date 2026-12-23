// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// interrupted is a running task with two interruptions at its step.
func interrupted() engine.Task {
	tk := task("active", "plan", "running")
	tk.Interruptions = map[string]int{"plan": 2}
	return tk
}

func TestInterruptionsInARow(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name            string
		before          int
		lost, byRunner  bool
		state, reason   string
		status          string
		wantCommentCode string
	}{
		{"first shutdown repeats", 0, false, true, "active", "", "waiting", engine.CodeRunInterrupted},
		{"second shutdown repeats", 1, false, true, "active", "", "waiting", engine.CodeRunInterrupted},
		{"third shutdown needs a person", 2, false, true, "needs_attention", engine.ReasonRunFailed, "", ""},
		{"first loss waits for the runner", 0, true, false, "needs_attention", engine.ReasonRunnerLost, "", ""},
		{"third loss needs a person", 2, true, false, "needs_attention", engine.ReasonRunFailed, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tk := task("active", "plan", "running")
			tk.Interruptions = map[string]int{"plan": tc.before}
			runner := uuid.New()
			tk.RunnerID = &runner
			c := cmd(engine.CmdRunFailed)
			c.Lost, c.Interrupted, c.Detail = tc.lost, tc.byRunner, "gone"
			got := decide(t, tk, flow(), c).Task
			status, reason := "", ""
			if got.StepStatus != nil {
				status = *got.StepStatus
			}
			if got.AttentionReason != nil {
				reason = *got.AttentionReason
			}
			if got.State != tc.state || status != tc.status || reason != tc.reason {
				t.Errorf("task = %s/%s/%s, want %s/%s/%s", got.State, status, reason, tc.state, tc.status, tc.reason)
			}
			if got.Interruptions["plan"] != tc.before+1 || got.Failures["plan"] != 0 {
				t.Errorf("interruptions = %d, failures = %d", got.Interruptions["plan"], got.Failures["plan"])
			}
			if tc.before == 2 && !strings.Contains(*got.AttentionDetail, "3 times in a row") {
				t.Errorf("detail = %q", *got.AttentionDetail)
			}
			if tc.wantCommentCode != "" {
				if ch := decide(t, tk, flow(), c); len(ch.Effects.Comments) != 1 || ch.Effects.Comments[0].Code != tc.wantCommentCode {
					t.Errorf("comments = %+v", ch.Effects.Comments)
				}
			}
		})
	}
}

func TestEveryOtherEndOfARunResetsTheInterruptions(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]func() engine.Command{
		"failure":     func() engine.Command { return cmd(engine.CmdRunFailed) },
		"usage limit": func() engine.Command { c := cmd(engine.CmdRunFailed); c.UsageLimit = true; return c },
		"stopped":     func() engine.Command { return cmd(engine.CmdRunStopped) },
		"outcome":     func() engine.Command { c := cmd(engine.CmdOutcome); c.Outcome = "planned"; return c },
		"blocked":     func() engine.Command { c := cmd(engine.CmdOutcome); c.Outcome = "blocked"; return c },
		"deferred":    func() engine.Command { return cmd(engine.CmdDefer) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := decide(t, interrupted(), flow(), c()).Task; got.Interruptions["plan"] != 0 {
				t.Errorf("interruptions = %d, want 0", got.Interruptions["plan"])
			}
		})
	}
	for _, kind := range []engine.CommandKind{engine.CmdRetry, engine.CmdMove} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			tk := interrupted()
			tk.State, tk.StepStatus, tk.CurrentRunID = "needs_attention", nil, nil
			c := cmd(kind)
			c.StepKey = "plan"
			if got := decide(t, tk, flow(), c).Task; got.Interruptions["plan"] != 0 {
				t.Errorf("interruptions = %d, want 0", got.Interruptions["plan"])
			}
		})
	}
	// A run that was never started changes nothing.
	if got := decide(t, interrupted(), flow(), cmd(engine.CmdRunNotStarted)).Task; got.Interruptions["plan"] != 2 {
		t.Errorf("after a refused run: interruptions = %d, want 2", got.Interruptions["plan"])
	}
}

func TestRunnerReturned(t *testing.T) {
	t.Parallel()
	runner := uuid.New()
	waiting := func(step, reason string) engine.Task {
		tk := task("needs_attention", step, "")
		tk.RunnerID, tk.AttentionReason = &runner, &reason
		tk.PullRequestURL = sp("https://github.com/example/shop/pull/1")
		tk.Interruptions, tk.Failures, tk.Visits = map[string]int{step: 1}, map[string]int{step: 1}, map[string]int{step: 2}
		return tk
	}
	returned := func(id uuid.UUID) engine.Command {
		c := cmd(engine.CmdRunnerReturned)
		c.RunnerID = &id
		return c
	}
	for step, status := range map[string]string{"plan": "waiting", "ready": "waiting", "ci": "checking"} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			ch := decide(t, waiting(step, engine.ReasonRunnerLost), flow(), returned(runner))
			at(t, ch, step, status)
			got := ch.Task
			if got.State != "active" || got.AttentionReason != nil || got.Interruptions[step] != 1 || got.Failures[step] != 1 || got.Visits[step] != 2 {
				t.Errorf("task = %+v", got)
			}
			if len(ch.Effects.Comments) != 1 || ch.Effects.Comments[0].Code != engine.CodeRunnerReturned {
				t.Errorf("comments = %+v", ch.Effects.Comments)
			}
			if (ch.Effects.OpenCheck != nil) != (status == "checking") {
				t.Errorf("check = %+v", ch.Effects.OpenCheck)
			}
			if ch.Effects.Inbox {
				t.Error("a task that continues has no new item for the inbox")
			}
		})
	}
	withoutPullRequest := waiting("ci", engine.ReasonRunnerLost)
	withoutPullRequest.PullRequestURL = nil
	for name, tc := range map[string]struct {
		task          engine.Task
		state, reason string
	}{
		"human step":                 {waiting("plan_ok", engine.ReasonRunnerLost), "active", ""},
		"step not in the workflow":   {waiting("gone", engine.ReasonRunnerLost), "needs_attention", engine.ReasonStepMissing},
		"check without pull request": {withoutPullRequest, "needs_attention", engine.ReasonCheckError},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ch := decide(t, tc.task, flow(), returned(runner))
			got := ch.Task
			reason := ""
			if got.AttentionReason != nil {
				reason = *got.AttentionReason
			}
			if got.State != tc.state || reason != tc.reason {
				t.Errorf("task = %+v, want %s %s", got, tc.state, tc.reason)
			}
			if tc.state == "active" {
				at(t, ch, "plan_ok", "waiting_for_person")
				if ch.Effects.OpenRequest == nil {
					t.Error("no new request")
				}
			}
			if !ch.Effects.Inbox {
				t.Error("a task that needs a person has no new item for the inbox")
			}
		})
	}
	for name, tc := range map[string]struct {
		task engine.Task
		id   uuid.UUID
	}{
		"another reason": {waiting("plan", engine.ReasonRunFailed), runner},
		"another runner": {waiting("plan", engine.ReasonRunnerLost), uuid.New()},
		"active":         {task("active", "plan", "waiting"), runner},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := engine.Decide(tc.task, flow(), returned(tc.id)); !isInvalidState(err) {
				t.Errorf("error = %v, want invalid state", err)
			}
		})
	}
}
