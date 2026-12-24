// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// ReadStanding reads what the orchestrator may do now: whether it is on and
// which keys of authority it uses alone. It decides who acts next on a waiting
// item.
func ReadStanding(ctx context.Context, q *sqlcgen.Queries) (engine.Standing, error) {
	o, err := q.GetOrchestrator(ctx)
	if db.IsNoRows(err) {
		return engine.Standing{}, nil
	}
	if err != nil {
		return engine.Standing{}, fmt.Errorf("read the orchestrator: %w", err)
	}
	if o.Mode == string(gen.ModeOff) {
		return engine.Standing{}, nil
	}
	stored, err := storedAuthority(ctx, q)
	if err != nil {
		return engine.Standing{}, err
	}
	out := engine.Standing{On: true, Alone: map[gen.OrchestratorKey]bool{}}
	for _, r := range table {
		out.Alone[r.key] = modeOf(r.key, stored) == gen.AuthorityAlone
	}
	if o.NotReactingCause != nil && o.NotReactingSince != nil {
		cause := gen.OrchestratorNotReactingCause(*o.NotReactingCause)
		out.NotReacting, out.NotReactingSince = &cause, *o.NotReactingSince
	}
	return out, nil
}

// publishProposals tells the inbox that the open proposals changed.
func publishProposals(tx *engine.Tx, id uuid.UUID, taskID *uuid.UUID) {
	tx.Publish(events.Event{Kind: events.KindInbox, ID: id, TaskID: taskID})
}

// announceProposal tells a person about a new proposal. A task that waits for a
// person already stands in the inbox, so its proposal adds no row and sends no
// message.
func announceProposal(ctx context.Context, tx *engine.Tx, id uuid.UUID, taskID *uuid.UUID) error {
	publishProposals(tx, id, taskID)
	n := engine.Notification{
		Kind: engine.NotifyNeedsPerson, Reason: engine.ReasonProposal, Audience: gen.AttentionAudiencePerson,
		Level: engine.LevelImportant,
	}
	if taskID != nil {
		t, err := tx.Queries().GetProposalTask(ctx, *taskID)
		if err != nil {
			return fmt.Errorf("read the task of the proposal: %w", err)
		}
		if t.WaitsForPerson {
			return nil
		}
		n.TaskID, n.ProjectID, n.TaskNumber, n.Title = t.ID, t.ProjectID, t.Number, t.Title
	}
	return tx.Notify(ctx, n)
}

// Proposals reads the entries of the proposals with these IDs, by ID.
func (g *Gate) Proposals(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (map[uuid.UUID]gen.OrchestratorLogEntry, error) {
	rows, err := q.ListOrchestratorEntriesByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the proposals: %w", err)
	}
	out := make(map[uuid.UUID]gen.OrchestratorLogEntry, len(rows))
	for _, r := range rows {
		e, err := g.entryOf(ctx, q, sqlcgen.GetOrchestratorEntryRow(r))
		if err != nil {
			return nil, err
		}
		out[r.OrchestratorLog.ID] = e
	}
	return out, nil
}
