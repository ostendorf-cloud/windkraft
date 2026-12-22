// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func openDependency() []engine.Dependency {
	return []engine.Dependency{{ID: uuid.New(), Number: 12, State: engine.StateActive}}
}

func TestQueueStepHoldsATaskWithOpenDependencies(t *testing.T) {
	t.Parallel()
	for name, steps := range map[string][]gen.Step{
		"before an agent step":     {queue("q", "next"), agent("a", o("ok", "next"))},
		"before a step of a check": {queue("q", "next"), human("gate", gen.Approval, o("approve", "next"))},
		"as the last step":         {queue("q", "next")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tk := task("new", "", "")
			tk.Dependencies = openDependency()
			ch := decide(t, tk, steps, cmd(engine.CmdStart))
			at(t, ch, "q", "waiting")

			// The outcome of the queue step changes nothing while it holds.
			c := cmd(engine.CmdOutcome)
			c.Outcome = steps[0].Outcomes[0].Key
			held := ch.Task
			held.Dependencies = tk.Dependencies
			if got := decide(t, held, steps, c); got.Changed {
				t.Errorf("a held task left the queue: %+v", got.Task)
			}
		})
	}
}

func TestStartAnywayIsValidOnlyForAHeldTaskAndACanceledDependency(t *testing.T) {
	t.Parallel()
	held := task("active", "ready", "waiting")
	held.Dependencies = openDependency()
	canceled := task("needs_attention", "ready", "")
	canceled.AttentionReason = sp(engine.ReasonDependencyCanceled)
	canceled.Dependencies = []engine.Dependency{{ID: uuid.New(), Number: 12, State: engine.StateCanceled}}

	for name, tk := range map[string]engine.Task{"held": held, "canceled dependency": canceled} {
		ch := decide(t, tk, flow(), cmd(engine.CmdStartAnyway))
		at(t, ch, "ready", "waiting")
		if !ch.Effects.WaiveDependencies || len(ch.Effects.Comments) != 1 ||
			ch.Effects.Comments[0].Code != engine.CodeStartedAnyway || ch.Effects.Comments[0].Body != "#12" {
			t.Errorf("%s: effects = %+v", name, ch.Effects)
		}
	}

	// The canceled dependency was removed: there is nothing to name.
	removed := task("needs_attention", "ready", "")
	removed.AttentionReason = sp(engine.ReasonDependencyCanceled)
	ch := decide(t, removed, flow(), cmd(engine.CmdStartAnyway))
	at(t, ch, "ready", "waiting")
	if len(ch.Effects.Comments) != 0 {
		t.Errorf("a note without a dependency: %+v", ch.Effects.Comments)
	}

	notHeld := task("active", "ready", "waiting")
	elsewhere := task("active", "plan", "waiting")
	elsewhere.Dependencies = openDependency()
	otherReason := task("needs_attention", "ready", "")
	otherReason.AttentionReason = sp(engine.ReasonRunFailed)
	for name, tk := range map[string]engine.Task{
		"no dependency": notHeld, "on an agent step": elsewhere, "another reason": otherReason, "done": task("done", "", ""),
	} {
		if _, err := engine.Decide(tk, flow(), cmd(engine.CmdStartAnyway)); !isInvalidState(err) {
			t.Errorf("%s: err = %v, want invalid_state", name, err)
		}
	}
}

func TestActionsOfferStartAnyway(t *testing.T) {
	t.Parallel()
	held := task("active", "ready", "waiting")
	held.Held = true
	canceled := task("needs_attention", "ready", "")
	canceled.AttentionReason = sp(engine.ReasonDependencyCanceled)
	for name, tk := range map[string]engine.Task{"held": held, "canceled dependency": canceled} {
		if !slices.Contains(engine.Actions(tk), gen.StartAnyway) {
			t.Errorf("%s: actions = %v", name, engine.Actions(tk))
		}
	}
	if slices.Contains(engine.Actions(task("active", "ready", "waiting")), gen.StartAnyway) {
		t.Error("a task without a dependency offers start anyway")
	}
}

func TestReleaseRunnerFreesATaskOnAQueueStep(t *testing.T) {
	t.Parallel()
	runner := uuid.New()
	tk := task("active", "ready", "waiting")
	tk.RunnerID = &runner
	c := cmd(engine.CmdReleaseRunner)
	c.ReadAccess = true
	ch := decide(t, tk, flow(), c)
	if ch.Task.RunnerID != nil || ch.Effects.Cleanup == nil || *ch.Effects.Cleanup != runner {
		t.Errorf("change = %+v", ch)
	}
}
