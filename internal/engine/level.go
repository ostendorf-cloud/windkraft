// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// The limit of urgent notifications of the installation: at most MaxUrgent
// within UrgentWindow.
const (
	MaxUrgent    = 3
	UrgentWindow = 24 * time.Hour
)

// minWaiting is how many open tasks have to wait for a task, so that its item
// may be urgent.
const minWaiting = 3

// defaultLevel is the level of an item that begins to wait, or that is passed on
// without a level. While the orchestrator is on, it chooses the level of what it
// has or passes on, so that is not pushed by itself.
func (s Standing) defaultLevel(audience gen.AttentionAudience, reason *gen.PersonReason) Level {
	if s.On && (audience == gen.AttentionAudienceOrchestrator || (reason != nil && *reason == gen.PersonReasonPassedOn)) {
		return LevelNormal
	}
	return LevelImportant
}

// waitsForPerson reports whether the task has an item that waits for a person.
func (t Task) waitsForPerson() bool {
	return inInbox(t) && t.AttentionAudience == gen.AttentionAudiencePerson
}

func (d *decision) setLevel() error {
	if !d.t.waitsForPerson() {
		return d.invalid("Only an item that waits for a person takes a level. Pass an item of the orchestrator on with a level")
	}
	level := d.c.Level
	if !gen.NotificationLevel(level).Valid() {
		return problem.Invalid(problem.Field("level", gen.InvalidFormat))
	}
	if d.t.AttentionLevel != nil && *d.t.AttentionLevel == level {
		return nil // Nothing changes and nothing is sent.
	}
	d.t.AttentionLevel = &level
	d.fx.Inbox = true
	return nil
}

// CheckLevel refuses the level urgent where the rules do not allow it: for
// set_level and for pass_on. A command the state of the task refuses, or that
// changes nothing, passes: the transition answers it. The task must be locked.
func (t *Tx) CheckLevel(ctx context.Context, task Task, kind CommandKind, level Level) error {
	if level != LevelUrgent {
		return nil
	}
	takes := kind == CmdPassOn && task.canPassOn() ||
		kind == CmdSetLevel && task.waitsForPerson() && (task.AttentionLevel == nil || *task.AttentionLevel != level)
	if !takes {
		return nil
	}
	waiting, err := t.q.WaitingOnTask(ctx, task.ID)
	if err != nil {
		return fmt.Errorf("read what waits for the task: %w", err)
	}
	if waiting.OpenTasks < minWaiting && !waiting.HasRelease {
		caught, err := t.q.TaskHasCaughtSecret(ctx, task.ID)
		if err != nil {
			return fmt.Errorf("look for a caught secret: %w", err)
		}
		if !caught {
			return problem.InvalidState(fmt.Sprintf("urgent is not allowed for this item: %d open tasks wait for the task and %d are needed, "+
				"neither it nor one of them has a target release, and it has no open caught secret. Use important", waiting.OpenTasks, minWaiting))
		}
	}
	// Held until the notification is stored, so that two requests cannot take
	// the same last place.
	if err := t.q.LockUrgentLimit(ctx); err != nil {
		return fmt.Errorf("lock the urgent limit: %w", err)
	}
	used, err := t.q.CountUrgentPromised(ctx, t.s.now().Add(-UrgentWindow))
	if err != nil {
		return fmt.Errorf("count urgent notifications: %w", err)
	}
	if used >= MaxUrgent {
		return problem.InvalidState(fmt.Sprintf("urgent is not allowed now: %d urgent notifications went out in the last 24 hours. Use important", MaxUrgent))
	}
	return nil
}
