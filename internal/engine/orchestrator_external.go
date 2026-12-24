// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// A delivery to a session outside is a turn without a run (decisions/0009).
// Every method here needs the row of the orchestrator locked, which
// LockOrchestrator does before anything else, as the gate does.

// LockOrchestrator locks the row of the orchestrator for the transaction.
// Without one found is false and the mode is off.
func (t *Tx) LockOrchestrator(ctx context.Context) (sqlcgen.GetOrchestratorForUpdateRow, bool, error) {
	return t.lockOrchestrator(ctx)
}

// TakeOverTurn drops an open turn from outside that a newer wait takes over.
// Its events are due again. It is no failed turn and counts for nothing.
func (t *Tx) TakeOverTurn(ctx context.Context, turn sqlcgen.OrchestratorTurn) error {
	now := t.s.now()
	// First the twins: afterwards the events of the turn look like them.
	if err := t.q.WakeTwinsOfTurn(ctx, sqlcgen.WakeTwinsOfTurnParams{TurnID: &turn.ID, Now: now}); err != nil {
		return fmt.Errorf("wake the newer events: %w", err)
	}
	if err := t.q.ReturnTurnEvents(ctx, sqlcgen.ReturnTurnEventsParams{TurnID: &turn.ID, Now: now}); err != nil {
		return fmt.Errorf("return the events: %w", err)
	}
	detail := "A new wait took the turn over before its notes were saved."
	if err := t.q.FinishOrchestratorTurn(ctx, sqlcgen.FinishOrchestratorTurnParams{ID: turn.ID, State: string(gen.TurnDropped), FailureDetail: &detail}); err != nil {
		return fmt.Errorf("drop the turn: %w", err)
	}
	t.publishTurn(turn.ID)
	t.observeTurnEnd(turn.Stage, turn.Source, gen.TurnDropped)
	return nil
}

// HasDelivery reports whether a turn for a session outside can be opened now:
// an event is due, and no run of a turn of the built-in orchestrator is left
// from before the mode changed.
func (s *Service) HasDelivery(ctx context.Context, q *sqlcgen.Queries) (bool, error) {
	due, err := q.HasDueEvent(ctx, s.now())
	if err != nil {
		return false, fmt.Errorf("look for a due event: %w", err)
	}
	if !due {
		return false, nil
	}
	live, err := q.HasLiveTurnRun(ctx)
	if err != nil {
		return false, fmt.Errorf("look for a live run of a turn: %w", err)
	}
	return !live, nil
}

// OpenExternalTurn opens the turn of a wait with the events it takes.
func (t *Tx) OpenExternalTurn(ctx context.Context, waitID uuid.UUID, interruptedFrom *uuid.UUID, take []uuid.UUID) (uuid.UUID, error) {
	id, err := t.q.InsertExternalTurn(ctx, sqlcgen.InsertExternalTurnParams{WaitID: &waitID, InterruptedFrom: interruptedFrom})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert turn: %w", err)
	}
	if err := t.q.TakeEvents(ctx, sqlcgen.TakeEventsParams{TurnID: &id, Ids: take}); err != nil {
		return uuid.Nil, fmt.Errorf("take the events: %w", err)
	}
	t.publishTurn(id)
	return id, nil
}

// EndExternalTurn ends a turn from outside with its notes: its events are done.
func (t *Tx) EndExternalTurn(ctx context.Context, turn sqlcgen.OrchestratorTurn, notes []byte) error {
	if err := t.q.FinishTurnEvents(ctx, &turn.ID); err != nil {
		return fmt.Errorf("finish the events: %w", err)
	}
	if err := t.q.SetOrchestratorTurnResult(ctx, sqlcgen.SetOrchestratorTurnResultParams{
		ID: turn.ID, State: string(gen.TurnDone), Notes: notes,
	}); err != nil {
		return fmt.Errorf("finish turn: %w", err)
	}
	t.publishTurn(turn.ID)
	t.observeTurnEnd(turn.Stage, turn.Source, gen.TurnDone)
	return nil
}

// OpenExternalTurnForUpdate locks the turn a write of a session names. It
// returns false when the turn is not the open one of a session outside.
func (t *Tx) OpenExternalTurnForUpdate(ctx context.Context, id uuid.UUID) (turn sqlcgen.OrchestratorTurn, open bool, err error) {
	turn, err = t.q.GetOrchestratorTurnForUpdate(ctx, id)
	if db.IsNoRows(err) {
		return turn, false, err
	}
	if err != nil {
		return turn, false, fmt.Errorf("lock turn: %w", err)
	}
	return turn, turn.Source == string(gen.TurnExternal) && turn.State == string(gen.TurnRunning), nil
}
