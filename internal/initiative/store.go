// SPDX-License-Identifier: Elastic-2.0

package initiative

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// lock loads the initiative with a row lock, so the checks and the change of
// one request cannot interleave with another request on the same initiative.
func lock(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (sqlcgen.Initiative, error) {
	row, err := q.GetInitiativeForUpdate(ctx, id)
	if db.IsNoRows(err) {
		return sqlcgen.Initiative{}, problem.ErrNotFound
	}
	if err != nil {
		return sqlcgen.Initiative{}, fmt.Errorf("lock initiative: %w", err)
	}
	return row, nil
}

// transition is the one place that writes the state of an initiative. The
// caller holds the lock of the row. It answers invalid_state when the state is
// not one of from.
func transition(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Initiative, from []State, to State) error {
	if !slices.Contains(from, State(row.State)) {
		return problem.InvalidState("The initiative is " + row.State + ", so this action is not valid")
	}
	if err := q.UpdateInitiativeState(ctx, sqlcgen.UpdateInitiativeStateParams{ID: row.ID, State: string(to)}); err != nil {
		return fmt.Errorf("update initiative state: %w", err)
	}
	return nil
}

// Lock loads the initiative with a row lock, for a caller that changes it in
// its own transaction.
func Lock(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (sqlcgen.Initiative, error) {
	return lock(ctx, q, id)
}

// SystemTransition moves a locked initiative for the system. It answers
// invalid_state for a move the table of system moves does not list.
func SystemTransition(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Initiative, to State) error {
	from := State(row.State)
	if !SystemMoveAllowed(from, to) {
		return problem.InvalidState("The system may not move an initiative from " + row.State + " to " + string(to))
	}
	return transition(ctx, q, row, []State{from}, to)
}
