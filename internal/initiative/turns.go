// SPDX-License-Identifier: Elastic-2.0

package initiative

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// Trigger is what starts a turn of the conversation.
type Trigger string

// The triggers of a turn.
const (
	TriggerCreated          Trigger = "created"
	TriggerAnswered         Trigger = "answered"
	TriggerChangesRequested Trigger = "changes_requested"
	TriggerMessage          Trigger = "message"
	TriggerRetry            Trigger = "retry"
)

// The states of a turn.
const (
	TurnPending   = "pending"
	TurnRunning   = "running"
	TurnSucceeded = "succeeded"
	TurnFailed    = "failed"
)

// enqueueTurn asks for a turn of the conversation in the transaction of the
// trigger. It does nothing for a final initiative and while no agent profile is
// set for the turns. A trigger while a turn is pending merges into that turn.
func enqueueTurn(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Initiative, trigger Trigger) error {
	if Final(State(row.State)) {
		return nil
	}
	settings, err := q.GetSettings(ctx)
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}
	if settings.InitiativeAgentProfile == nil {
		return nil
	}
	if _, err := q.InsertPendingInitiativeTurn(ctx, sqlcgen.InsertPendingInitiativeTurnParams{InitiativeID: row.ID, Trigger: string(trigger)}); err != nil {
		return fmt.Errorf("queue turn: %w", err)
	}
	return nil
}

// PostInitiativeMessage stores a free message of a person and starts a turn.
func (h *Handlers) PostInitiativeMessage(ctx context.Context, req gen.PostInitiativeMessageRequestObject) (gen.PostInitiativeMessageResponseObject, error) {
	user, err := userOf(ctx)
	if err != nil {
		return nil, err
	}
	body := req.Body.Body
	out, err := h.act(ctx, req.InitiativeId, func(q *sqlcgen.Queries, row sqlcgen.Initiative) error {
		return AddMessage(ctx, q, row, user, body)
	})
	if err != nil {
		return nil, err
	}
	return gen.PostInitiativeMessage201JSONResponse(out), nil
}

// AddMessage stores a free message of a person on an initiative and queues a
// turn, in the transaction of the caller, which holds the lock of the row. It
// answers invalid_state for a final initiative. The caller publishes the change
// after the commit.
func AddMessage(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Initiative, user uuid.UUID, body string) error {
	if Final(State(row.State)) {
		return problem.InvalidState("The initiative is " + row.State + ", so this action is not valid")
	}
	if _, err := q.InsertInitiativeMessage(ctx, sqlcgen.InsertInitiativeMessageParams{
		InitiativeID: row.ID, Body: body, CreatedByUserID: user,
	}); err != nil {
		return fmt.Errorf("insert message: %w", err)
	}
	return enqueueTurn(ctx, q, row, TriggerMessage)
}

// RetryInitiativeTurn queues a new turn when the newest turn failed.
func (h *Handlers) RetryInitiativeTurn(ctx context.Context, req gen.RetryInitiativeTurnRequestObject) (gen.RetryInitiativeTurnResponseObject, error) {
	if _, err := userOf(ctx); err != nil {
		return nil, err
	}
	out, err := h.act(ctx, req.InitiativeId, func(q *sqlcgen.Queries, row sqlcgen.Initiative) error {
		if Final(State(row.State)) {
			return problem.InvalidState("The initiative is " + row.State + ", so this action is not valid")
		}
		settings, err := q.GetSettings(ctx)
		if err != nil {
			return fmt.Errorf("read settings: %w", err)
		}
		if settings.InitiativeAgentProfile == nil {
			return problem.Conflict("The conversation is off: no agent profile is set for it")
		}
		last, err := q.GetLastInitiativeTurn(ctx, row.ID)
		if db.IsNoRows(err) || (err == nil && last.State != TurnFailed) {
			return problem.Conflict("The newest turn did not fail")
		}
		if err != nil {
			return fmt.Errorf("load last turn: %w", err)
		}
		return enqueueTurn(ctx, q, row, TriggerRetry)
	})
	if err != nil {
		return nil, err
	}
	return gen.RetryInitiativeTurn200JSONResponse(out), nil
}

// messagesOf converts the stored messages, oldest first.
func messagesOf(rows []sqlcgen.ListInitiativeMessagesRow) []gen.InitiativeMessage {
	out := make([]gen.InitiativeMessage, 0, len(rows))
	for _, r := range rows {
		out = append(out, gen.InitiativeMessage{Id: r.ID, Body: r.Body, CreatedByUserId: r.CreatedByUserID, CreatedAt: r.CreatedAt})
	}
	return out
}

// turnsOf converts the newest turns, newest first.
func turnsOf(rows []sqlcgen.ListInitiativeTurnsRow) []gen.InitiativeTurn {
	out := make([]gen.InitiativeTurn, 0, len(rows))
	for _, r := range rows {
		t := gen.InitiativeTurn{
			Id: r.ID, Trigger: r.Trigger, State: r.State, RunId: r.RunID, BriefBytes: intPtr(r.BriefBytes),
			FailureDetail: r.FailureDetail, Comment: r.Comment, CreatedAt: r.CreatedAt,
		}
		if r.HasUsage {
			t.InputTokens, t.OutputTokens = &r.InputTokens, &r.OutputTokens
			t.CacheReadTokens, t.CostMicros = &r.CacheReadTokens, &r.CostMicros
		}
		out = append(out, t)
	}
	return out
}
