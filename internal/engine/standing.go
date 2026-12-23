// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Standing is what the orchestrator may do at this moment. The zero value is
// the orchestrator that is off.
type Standing struct {
	// On says that the mode is not off.
	On bool
	// Alone holds the keys of authority the orchestrator uses without asking.
	Alone map[gen.OrchestratorKey]bool
}

// StandingSource reads the standing in a transaction. The package of the
// orchestrator provides it: the engine does not know how it is stored.
type StandingSource func(ctx context.Context, q *sqlcgen.Queries) (Standing, error)

// audience is who the things without a key are for, such as a runner that is
// not ready: the orchestrator while it is on.
func (s Standing) audience() gen.AttentionAudience {
	if s.On {
		return gen.AttentionAudienceOrchestrator
	}
	return gen.AttentionAudiencePerson
}

// KeyOfStep says which row of the table of authority answers a human step. The
// gate of the orchestrator and the lists use this one mapping.
func KeyOfStep(s gen.Step) (gen.OrchestratorKey, bool) {
	if s.Human == nil {
		return "", false
	}
	switch s.Human.Kind {
	case gen.Approval:
		if s.SkipForUserTasks != nil && *s.SkipForUserTasks {
			return gen.KeyTriage, true
		}
		return gen.KeyPlan, true
	case gen.Answers:
		return gen.KeyAnswers, true
	case gen.Action:
		return gen.KeyConfirmAction, true
	}
	return "", false
}

// waitingItem is what decides who acts next on an item that begins to wait.
type waitingItem struct {
	passedOn bool
	// step is the human step of an item that waits on one.
	step *gen.Step
	// fault is the attention reason of an item that needs attention.
	fault string
}

// whoActs says who acts next on an item, and why it needs a person. The first
// rule that fits wins. The reason is nil for the orchestrator. While it is off,
// the reason is never authority, and an item without another reason has nil.
func (s Standing) whoActs(i waitingItem) (gen.AttentionAudience, *gen.PersonReason) {
	person := func(r gen.PersonReason) (gen.AttentionAudience, *gen.PersonReason) {
		return gen.AttentionAudiencePerson, &r
	}
	key := gen.KeyRuns
	switch {
	case i.passedOn:
		return person(gen.PersonReasonPassedOn)
	case i.step != nil && i.step.Human != nil && i.step.Human.Kind == gen.Action:
		return person(gen.PersonReasonAction)
	case i.step != nil && workflow.PersonOnly(*i.step):
		return person(gen.PersonReasonPersonOnly)
	case i.fault == ReasonLimitReached:
		return person(gen.PersonReasonLimit)
	case !s.On:
		return gen.AttentionAudiencePerson, nil
	}
	if i.step != nil {
		var ok bool
		if key, ok = KeyOfStep(*i.step); !ok {
			return person(gen.PersonReasonAuthority)
		}
	}
	if !s.Alone[key] {
		return person(gen.PersonReasonAuthority)
	}
	return gen.AttentionAudienceOrchestrator, nil
}

// place sets who acts next on the item that begins to wait now.
func (d *decision) place(step *gen.Step, fault string) {
	d.t.AttentionAudience, d.t.PersonReason = d.c.Standing.whoActs(waitingItem{
		passedOn: d.t.PassedOnReason != nil, step: step, fault: fault,
	})
}

// reassign moves a waiting item that the orchestrator may not keep to a person.
// It changes only who acts next. An item never moves the other way.
func (d *decision) reassign() error {
	if !inInbox(d.t) || d.t.AttentionAudience != gen.AttentionAudienceOrchestrator {
		return nil
	}
	i := waitingItem{passedOn: d.t.PassedOnReason != nil}
	if d.t.State == StateNeedsAttention {
		i.fault = deref(d.t.AttentionReason)
	} else {
		idx, ok := d.currentStep()
		if !ok {
			return nil
		}
		i.step = &d.steps[idx]
	}
	if audience, reason := d.c.Standing.whoActs(i); audience != d.t.AttentionAudience {
		d.t.AttentionAudience, d.t.PersonReason = audience, reason
	}
	return nil
}

// standing reads what the orchestrator may do, in this transaction. Without a
// source it is off.
func (t *Tx) standing(ctx context.Context) (Standing, error) {
	if t.s.standingSource == nil {
		return Standing{}, nil
	}
	s, err := t.s.standingSource(ctx, t.q)
	if err != nil {
		return Standing{}, fmt.Errorf("read what the orchestrator may do: %w", err)
	}
	return s, nil
}

// Reassign moves every item of the orchestrator that it may not keep to a
// person, each in its own transaction and without a notification. The server
// calls it after a change of the mode or the authority, and every tick calls it
// for an item that began to wait while they changed.
func (s *Service) Reassign(ctx context.Context) error {
	ids, err := sqlcgen.New(s.pool).ListOrchestratorItems(ctx)
	if err != nil {
		return fmt.Errorf("list the items of the orchestrator: %w", err)
	}
	for _, id := range ids {
		if err := s.reassignOne(ctx, id); err != nil {
			// One task that cannot be read does not hold up the others.
			s.logger.ErrorContext(ctx, "move an item to a person", slog.String("task_id", id.String()), slog.Any("error", err))
		}
	}
	return nil
}

func (s *Service) reassignOne(ctx context.Context, id uuid.UUID) error {
	// Without a lock first: an item the orchestrator keeps costs no write.
	keeps := false
	if err := s.Do(ctx, func(tx *Tx) error {
		_, snap, steps, err := tx.Snapshot(ctx, id, false)
		if err != nil {
			return err
		}
		standing, err := tx.standing(ctx)
		if err != nil {
			return err
		}
		change, err := Decide(snap, steps, Command{Kind: CmdReassign, Now: s.now(), Standing: standing})
		if err != nil {
			return err
		}
		keeps = !change.Changed
		return nil
	}); err != nil || keeps {
		return err
	}
	_, err := s.Apply(ctx, id, Command{Kind: CmdReassign})
	return err
}
