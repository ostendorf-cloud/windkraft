// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// The bounds of the minutes without a reaction. The column has the same ones.
const (
	defaultNoReactionMinutes = 60
	minNoReactionMinutes     = 5
	maxNoReactionMinutes     = 7 * 24 * 60
)

// Handlers implements the operations of the contract about the orchestrator.
// What a person does needs a session: no model accepts its own proposal.
type Handlers struct {
	gate *Gate
}

// NewHandlers returns the handlers on the gate.
func NewHandlers(gate *Gate) *Handlers { return &Handlers{gate: gate} }

func (h *Handlers) view(ctx context.Context, q *sqlcgen.Queries) (gen.Orchestrator, error) {
	out := gen.Orchestrator{Mode: gen.ModeOff, NoReactionMinutes: defaultNoReactionMinutes}
	o, err := q.GetOrchestrator(ctx)
	switch {
	case db.IsNoRows(err):
	case err != nil:
		return out, fmt.Errorf("read the orchestrator: %w", err)
	default:
		out.Mode = gen.OrchestratorMode(o.Mode)
		out.NoReactionMinutes = int(o.NoReactionMinutes)
		if o.NotReactingCause != nil && o.NotReactingSince != nil {
			out.NotReacting = &gen.OrchestratorNotReacting{
				Cause: gen.OrchestratorNotReactingCause(*o.NotReactingCause), Since: *o.NotReactingSince,
			}
		}
		if o.TokenCreatedAt != nil && o.TokenCreatedBy != nil {
			login, err := q.GetUserLogin(ctx, *o.TokenCreatedBy)
			if err != nil {
				return out, fmt.Errorf("read the user of the token: %w", err)
			}
			out.Token = &gen.OrchestratorToken{CreatedAt: *o.TokenCreatedAt, CreatedBy: login, LastUsedAt: o.TokenLastUsedAt}
		}
	}
	stored, err := storedAuthority(ctx, q)
	if err != nil {
		return out, err
	}
	out.Authority = authority(stored)
	if err := h.turnView(ctx, q, &out); err != nil {
		return out, err
	}
	n, err := q.CountOpenProposals(ctx)
	if err != nil {
		return out, fmt.Errorf("count the proposals: %w", err)
	}
	out.OpenProposals = int(n)
	return out, nil
}

// GetOrchestrator returns the mode, the authority and the token without its value.
func (h *Handlers) GetOrchestrator(ctx context.Context, _ gen.GetOrchestratorRequestObject) (gen.GetOrchestratorResponseObject, error) {
	out, err := h.view(ctx, sqlcgen.New(h.gate.svc.Pool()))
	if err != nil {
		return nil, err
	}
	return gen.GetOrchestrator200JSONResponse(out), nil
}

// change runs fn with the row of the orchestrator locked and announces the change.
func (h *Handlers) change(ctx context.Context, fn func(tx *engine.Tx) error) error {
	return h.gate.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		if err := q.EnsureOrchestrator(ctx); err != nil {
			return fmt.Errorf("create the orchestrator: %w", err)
		}
		if _, err := q.GetOrchestratorForUpdate(ctx); err != nil {
			return fmt.Errorf("lock the orchestrator: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: uuid.Nil})
		return fn(tx)
	})
}

// UpdateOrchestrator changes the mode and the authority.
func (h *Handlers) UpdateOrchestrator(ctx context.Context, req gen.UpdateOrchestratorRequestObject) (gen.UpdateOrchestratorResponseObject, error) {
	if _, err := auth.SessionUser(ctx); err != nil {
		return nil, err
	}
	var body gen.OrchestratorUpdate
	if req.Body != nil {
		body = *req.Body
	}
	turns, err := turnSettings(body)
	if err != nil {
		return nil, err
	}
	if m := body.NoReactionMinutes; m != nil && (*m < minNoReactionMinutes || *m > maxNoReactionMinutes) {
		return nil, problem.Invalid(problem.Field("no_reaction_minutes", gen.OutOfRange))
	}
	if body.Authority != nil {
		for i, a := range *body.Authority {
			r, ok := rowOf(a.Key)
			field := fmt.Sprintf("authority.%d", i)
			if !ok {
				return nil, problem.Invalid(problem.Field(field+".key", gen.InvalidFormat))
			}
			if len(r.allowed) == 1 {
				return nil, problem.Invalid(problem.FieldWithDetail(field+".key", gen.InvalidFormat, "This key cannot change."))
			}
			if !slices.Contains(r.allowed, a.Mode) {
				return nil, problem.Invalid(problem.FieldWithDetail(field+".mode", gen.InvalidFormat, "The key does not take this mode."))
			}
		}
	}
	var out gen.Orchestrator
	err = h.change(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		if err := turns.checkRuns(ctx, q); err != nil {
			return err
		}
		if err := turns.store(ctx, q); err != nil {
			return err
		}
		if body.Mode != nil {
			before, err := q.GetOrchestrator(ctx)
			if err != nil {
				return fmt.Errorf("read the orchestrator: %w", err)
			}
			if err := q.SetOrchestratorMode(ctx, string(*body.Mode)); err != nil {
				return fmt.Errorf("set the mode: %w", err)
			}
			// Both belong to the orchestrator that was on before.
			if before.Mode != string(*body.Mode) {
				if err := tx.EndTurns(ctx); err != nil {
					return err
				}
				if err := q.SetFailedTurns(ctx, 0); err != nil {
					return fmt.Errorf("reset the failed turns: %w", err)
				}
				if err := q.SetNotReacting(ctx, sqlcgen.SetNotReactingParams{}); err != nil {
					return fmt.Errorf("reset the state: %w", err)
				}
				tx.Publish(events.Event{Kind: events.KindInbox})
			}
		}
		if m := body.NoReactionMinutes; m != nil {
			if err := q.SetNoReactionMinutes(ctx, int32(*m)); err != nil { //nolint:gosec // At most 10080.
				return fmt.Errorf("set the minutes without a reaction: %w", err)
			}
		}
		if body.Authority != nil {
			for _, a := range *body.Authority {
				r, _ := rowOf(a.Key)
				// Only what differs from the default is stored.
				var err error
				if a.Mode == r.def {
					err = q.DeleteOrchestratorAuthority(ctx, string(a.Key))
				} else {
					err = q.SetOrchestratorAuthority(ctx, sqlcgen.SetOrchestratorAuthorityParams{Key: string(a.Key), Mode: string(a.Mode)})
				}
				if err != nil {
					return fmt.Errorf("set the authority: %w", err)
				}
			}
		}
		var err error
		out, err = h.view(ctx, q)
		return err
	})
	if err != nil {
		return nil, err
	}
	// What the orchestrator may not keep any more goes to a person at once. A
	// failure here is caught up by the next tick of the scheduler.
	if err := h.gate.svc.Reassign(context.WithoutCancel(ctx)); err != nil {
		h.gate.logger.ErrorContext(ctx, "move the items of the orchestrator", "error", err)
	}
	return gen.UpdateOrchestrator200JSONResponse(out), nil
}

// CreateOrchestratorToken makes the one token. A new one replaces the old one.
func (h *Handlers) CreateOrchestratorToken(ctx context.Context, _ gen.CreateOrchestratorTokenRequestObject) (gen.CreateOrchestratorTokenResponseObject, error) {
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	value, hash, err := token.NewWithPrefix(rand.Reader, token.OrchestratorPrefix)
	if err != nil {
		return nil, fmt.Errorf("make the token: %w", err)
	}
	var out gen.Orchestrator
	err = h.change(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		if err := q.SetOrchestratorToken(ctx, sqlcgen.SetOrchestratorTokenParams{TokenHash: hash, CreatedBy: &u.ID}); err != nil {
			return fmt.Errorf("store the token: %w", err)
		}
		var err error
		out, err = h.view(ctx, q)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.CreateOrchestratorToken201JSONResponse{Token: value, OrchestratorToken: *out.Token}, nil
}

// DeleteOrchestratorToken revokes the token.
func (h *Handlers) DeleteOrchestratorToken(ctx context.Context, _ gen.DeleteOrchestratorTokenRequestObject) (gen.DeleteOrchestratorTokenResponseObject, error) {
	if _, err := auth.SessionUser(ctx); err != nil {
		return nil, err
	}
	err := h.change(ctx, func(tx *engine.Tx) error {
		if err := tx.Queries().DeleteOrchestratorToken(ctx); err != nil {
			return fmt.Errorf("revoke the token: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.DeleteOrchestratorToken204Response{}, nil
}

// ListOrchestratorLog returns a page of the log, newest first.
func (h *Handlers) ListOrchestratorLog(ctx context.Context, req gen.ListOrchestratorLogRequestObject) (gen.ListOrchestratorLogResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	p := sqlcgen.ListOrchestratorEntriesParams{
		TaskID: req.Params.TaskId, HasCursor: cursor.ID != uuid.Nil, AfterID: cursor.ID, PageSize: page.Fetch(size),
	}
	if req.Params.State != nil {
		s := string(*req.Params.State)
		p.State = &s
	}
	if req.Params.Key != nil {
		k := string(*req.Params.Key)
		p.Key = &k
	}
	q := sqlcgen.New(h.gate.svc.Pool())
	rows, err := q.ListOrchestratorEntries(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list the log: %w", err)
	}
	rows, next := page.Cut(rows, size, func(r sqlcgen.ListOrchestratorEntriesRow) page.Cursor {
		return page.Cursor{ID: r.OrchestratorLog.ID}
	})
	items := make([]gen.OrchestratorLogEntry, 0, len(rows))
	for _, r := range rows {
		item, err := h.gate.entryOf(ctx, q, sqlcgen.GetOrchestratorEntryRow(r))
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return gen.ListOrchestratorLog200JSONResponse{Items: items, NextCursor: next}, nil
}

// AcceptOrchestratorProposal performs a proposal.
func (h *Handlers) AcceptOrchestratorProposal(ctx context.Context, req gen.AcceptOrchestratorProposalRequestObject) (gen.AcceptOrchestratorProposalResponseObject, error) {
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.gate.Accept(ctx, req.EntryId, u.ID)
	if err != nil {
		return nil, err
	}
	return gen.AcceptOrchestratorProposal200JSONResponse(out), nil
}

// DeclineOrchestratorProposal closes a proposal.
func (h *Handlers) DeclineOrchestratorProposal(ctx context.Context, req gen.DeclineOrchestratorProposalRequestObject) (gen.DeclineOrchestratorProposalResponseObject, error) {
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	var comment *string
	if req.Body != nil && req.Body.Comment != nil && *req.Body.Comment != "" {
		comment = req.Body.Comment
	}
	out, err := h.gate.Decline(ctx, req.EntryId, u.ID, comment)
	if err != nil {
		return nil, err
	}
	return gen.DeclineOrchestratorProposal200JSONResponse(out), nil
}

// TakeBackOrchestratorAction undoes an action.
func (h *Handlers) TakeBackOrchestratorAction(ctx context.Context, req gen.TakeBackOrchestratorActionRequestObject) (gen.TakeBackOrchestratorActionResponseObject, error) {
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	comment, confirm := "", false
	if b := req.Body; b != nil {
		if b.Comment != nil {
			comment = strings.TrimSpace(*b.Comment)
		}
		confirm = b.Confirm != nil && *b.Confirm
	}
	out, err := h.gate.TakeBack(ctx, req.EntryId, u.ID, comment, confirm)
	if err != nil {
		return nil, err
	}
	return gen.TakeBackOrchestratorAction200JSONResponse(out), nil
}
