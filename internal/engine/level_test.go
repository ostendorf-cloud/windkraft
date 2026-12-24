// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func lv(l engine.Level) *engine.Level { return &l }

func levelOfItem(t engine.Task) engine.Level {
	if t.AttentionLevel == nil {
		return ""
	}
	return *t.AttentionLevel
}

// alone is the orchestrator that is on and uses these keys without asking.
func alone(keys ...gen.OrchestratorKey) engine.Standing {
	s := engine.Standing{On: true, Alone: map[gen.OrchestratorKey]bool{}}
	for _, k := range keys {
		s.Alone[k] = true
	}
	return s
}

func TestTheLevelAnItemStartsWith(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		standing engine.Standing
		reason   string
		want     engine.Level
		audience gen.AttentionAudience
	}{
		{"off", engine.Standing{}, engine.ReasonRunFailed, engine.LevelImportant, gen.AttentionAudiencePerson},
		{"with the orchestrator", alone(gen.KeyRuns), engine.ReasonRunFailed, engine.LevelNormal, gen.AttentionAudienceOrchestrator},
		{"the authority asks", alone(), engine.ReasonRunFailed, engine.LevelImportant, gen.AttentionAudiencePerson},
		{"a limit", alone(gen.KeyRuns), engine.ReasonLimitReached, engine.LevelImportant, gen.AttentionAudiencePerson},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			attention := cmd(engine.CmdAttention)
			attention.Reason, attention.Standing = c.reason, c.standing
			got := decide(t, task("active", "plan", "waiting"), flow(), attention).Task
			if levelOfItem(got) != c.want || got.AttentionAudience != c.audience {
				t.Errorf("level = %q for %s, want %q for %s", levelOfItem(got), got.AttentionAudience, c.want, c.audience)
			}
		})
	}
}

func TestTheLevelAHumanStepStartsWith(t *testing.T) {
	t.Parallel()
	approval := human("plan", gen.Approval)
	for _, c := range []struct {
		name     string
		step     gen.Step
		standing engine.Standing
		want     engine.Level
		audience gen.AttentionAudience
	}{
		{"off", approval, engine.Standing{}, engine.LevelImportant, gen.AttentionAudiencePerson},
		{"with the orchestrator", approval, standingOn(), engine.LevelNormal, gen.AttentionAudienceOrchestrator},
		{"a concept approval", personOnly(human("concept", gen.Approval)), standingOn(), engine.LevelImportant, gen.AttentionAudiencePerson},
		{"an action step", human("release", gen.Action), standingOn(), engine.LevelImportant, gen.AttentionAudiencePerson},
		{"an approval under ask", approval, standingOn(gen.KeyPlan), engine.LevelImportant, gen.AttentionAudiencePerson},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := waits(t, &c.step, "", c.standing).Task
			if levelOfItem(got) != c.want || got.AttentionAudience != c.audience {
				t.Errorf("level = %q for %s, want %q for %s", levelOfItem(got), got.AttentionAudience, c.want, c.audience)
			}
		})
	}
}

// waitingFor is a task whose item waits for the audience with a level.
func waitingFor(audience gen.AttentionAudience, level engine.Level) engine.Task {
	tk := task("needs_attention", "plan", "")
	reason := engine.ReasonRunFailed
	tk.AttentionReason, tk.AttentionAudience, tk.AttentionLevel = &reason, audience, lv(level)
	return tk
}

func TestPassingOnSetsTheLevel(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name        string
		level, want engine.Level
		standing    engine.Standing
	}{
		{"without a level", "", engine.LevelNormal, alone(gen.KeyRuns)},
		{"with a level", engine.LevelUrgent, engine.LevelUrgent, alone(gen.KeyRuns)},
		{"after the orchestrator was switched off", "", engine.LevelImportant, engine.Standing{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			pass := cmd(engine.CmdPassOn)
			pass.Reason, pass.Level, pass.Standing = "Decide.", c.level, c.standing
			got := decide(t, waitingFor(gen.AttentionAudienceOrchestrator, engine.LevelNormal), flow(), pass)
			if levelOfItem(got.Task) != c.want || !got.Effects.Inbox {
				t.Errorf("level = %q, inbox %t", levelOfItem(got.Task), got.Effects.Inbox)
			}
		})
	}
}

func TestSettingALevel(t *testing.T) {
	t.Parallel()
	set := cmd(engine.CmdSetLevel)
	set.Level, set.Standing = engine.LevelImportant, alone(gen.KeyRuns)

	got := decide(t, waitingFor(gen.AttentionAudiencePerson, engine.LevelNormal), flow(), set)
	if levelOfItem(got.Task) != engine.LevelImportant || !got.Effects.Inbox || len(got.Effects.Comments) != 0 {
		t.Errorf("change = %+v", got)
	}
	if same := decide(t, got.Task, flow(), set); same.Changed {
		t.Errorf("the same level changed the task: %+v", same)
	}
	for name, tk := range map[string]engine.Task{
		"with the orchestrator": waitingFor(gen.AttentionAudienceOrchestrator, engine.LevelNormal),
		"without an item":       task("active", "plan", "waiting"),
	} {
		if _, err := engine.Decide(tk, flow(), set); !isInvalidState(err) {
			t.Errorf("%s: error = %v, want invalid_state", name, err)
		}
	}
}

// The level belongs to the item: it ends with it, and the next item starts with
// the default.
func TestTheNextItemStartsWithTheDefault(t *testing.T) {
	t.Parallel()
	tk := waitingFor(gen.AttentionAudiencePerson, engine.LevelUrgent)
	done := decide(t, tk, flow(), cmd(engine.CmdCancel)).Task
	if done.AttentionLevel != nil {
		t.Errorf("level of a canceled task = %q", *done.AttentionLevel)
	}
	retried := decide(t, tk, flow(), cmd(engine.CmdRetry)).Task
	if retried.AttentionLevel != nil {
		t.Errorf("level of a task that runs again = %q", *retried.AttentionLevel)
	}
	fail := cmd(engine.CmdAttention)
	fail.Reason = engine.ReasonRunFailed
	if again := decide(t, retried, flow(), fail).Task; levelOfItem(again) != engine.LevelImportant {
		t.Errorf("level of the next item = %q", levelOfItem(again))
	}
}

func TestAnItemTheOrchestratorMayNotKeepIsImportant(t *testing.T) {
	t.Parallel()
	got := decide(t, waitingFor(gen.AttentionAudienceOrchestrator, engine.LevelNormal), flow(), cmd(engine.CmdReassign))
	if levelOfItem(got.Task) != engine.LevelImportant || got.Effects.Inbox {
		t.Errorf("level = %q, inbox %t", levelOfItem(got.Task), got.Effects.Inbox)
	}
}
