// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"fmt"
	"strconv"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func turnToAPI(r sqlcgen.ListOrchestratorTurnsRow) (gen.OrchestratorTurn, error) {
	out := gen.OrchestratorTurn{
		Id: r.ID, Source: gen.OrchestratorTurnSource(r.Source), Stage: gen.OrchestratorTurnStage(r.Stage), State: gen.OrchestratorTurnState(r.State), RunId: r.RunID,
		Attempts: int(r.Attempts), Comment: r.Comment, FailureDetail: r.FailureDetail,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if r.BriefBytes != nil {
		n := int(*r.BriefBytes)
		out.BriefBytes = &n
	}
	if len(r.Notes) > 0 {
		notes, err := decodeNotes(r.Notes)
		if err != nil {
			return out, err
		}
		out.Notes = &notes
	}
	if r.CostMicros > 0 {
		out.CostUsd = usd(&r.CostMicros)
	}
	if r.InputTokens > 0 || r.OutputTokens > 0 {
		out.InputTokens, out.OutputTokens = &r.InputTokens, &r.OutputTokens
	}
	return out, nil
}

// ListOrchestratorTurns lists the turns, newest first.
func (h *Handlers) ListOrchestratorTurns(ctx context.Context, req gen.ListOrchestratorTurnsRequestObject) (gen.ListOrchestratorTurnsResponseObject, error) {
	c, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	var before int64
	if c.Name != "" {
		if before, err = strconv.ParseInt(c.Name, 10, 64); err != nil {
			return nil, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
		}
	}
	size := page.Size(req.Params.Limit)
	rows, err := sqlcgen.New(h.gate.svc.Pool()).ListOrchestratorTurns(ctx, sqlcgen.ListOrchestratorTurnsParams{
		HasCursor: c.Name != "", BeforeOrder: before, PageSize: page.Fetch(size),
	})
	if err != nil {
		return nil, fmt.Errorf("list the turns: %w", err)
	}
	rows, next := page.Cut(rows, size, func(r sqlcgen.ListOrchestratorTurnsRow) page.Cursor {
		return page.Cursor{Name: strconv.FormatInt(r.WriteOrder, 10), ID: r.ID}
	})
	times, err := sqlcgen.New(h.gate.svc.Pool()).ListOpenTimes(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the times: %w", err)
	}
	out := gen.ListOrchestratorTurns200JSONResponse{
		Items: make([]gen.OrchestratorTurn, 0, len(rows)), NextCursor: next, OpenTimes: make([]gen.OrchestratorTime, 0, len(times)),
	}
	for _, t := range times {
		out.OpenTimes = append(out.OpenTimes, gen.OrchestratorTime{Id: t.ID, At: t.At, Note: t.Note})
	}
	for _, r := range rows {
		item, err := turnToAPI(r)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// RetryOrchestratorTurn lets the events of failed turns wake a new one.
func (h *Handlers) RetryOrchestratorTurn(ctx context.Context, req gen.RetryOrchestratorTurnRequestObject) (gen.RetryOrchestratorTurnResponseObject, error) {
	if _, err := auth.SessionUser(ctx); err != nil {
		return nil, err
	}
	var out gen.OrchestratorTurn
	err := h.gate.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		turn, err := q.GetOrchestratorTurn(ctx, req.TurnId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the turn: %w", err)
		}
		if turn.State != string(gen.TurnFailed) {
			return problem.Conflict("The turn did not fail.")
		}
		n, err := q.UnparkEvents(ctx, h.gate.svc.Now())
		if err != nil {
			return fmt.Errorf("open the events: %w", err)
		}
		if n == 0 {
			return problem.Conflict("Nothing is left of the turn.")
		}
		tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: turn.ID})
		tx.After(func(context.Context) { h.gate.svc.Wake() })
		out, err = turnToAPI(sqlcgen.ListOrchestratorTurnsRow{
			ID: turn.ID, Source: turn.Source, Stage: turn.Stage, State: turn.State, RunID: turn.RunID, Attempts: turn.Attempts,
			Comment: turn.Comment, FailureDetail: turn.FailureDetail, BriefBytes: turn.BriefBytes, Notes: turn.Notes,
			CreatedAt: turn.CreatedAt, UpdatedAt: turn.UpdatedAt,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.RetryOrchestratorTurn200JSONResponse(out), nil
}
