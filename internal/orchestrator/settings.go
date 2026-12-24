// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/settings"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// maxDailyLimit is the largest daily limit, in US dollars.
const maxDailyLimit = 1e9

// turnChange is what an update changes about the turns. A nil field stays.
type turnChange struct {
	sortRun, decideRun *[]byte
	limit              **int64
}

// turnSettings checks the fields of the turns of an update. Absent keeps a
// value and null clears it.
func (h *Handlers) turnSettings(ctx context.Context, body gen.OrchestratorUpdate) (turnChange, error) {
	var out turnChange
	q := sqlcgen.New(h.gate.svc.Pool())
	run := func(field string, raw json.RawMessage) (*[]byte, error) {
		if len(raw) == 0 {
			return nil, nil
		}
		var choice *gen.RunChoice
		if err := json.Unmarshal(raw, &choice); err != nil {
			return nil, problem.Invalid(problem.Field(field, gen.InvalidFormat))
		}
		if choice != nil {
			fields, err := settings.ValidateRun(ctx, q, field, *choice)
			if err != nil {
				return nil, err
			}
			if len(fields) > 0 {
				return nil, problem.Invalid(fields...)
			}
		}
		stored, err := workflow.ChoiceToJSON(choice)
		if err != nil {
			return nil, fmt.Errorf("encode the run choice: %w", err)
		}
		return &stored, nil
	}
	var err error
	if out.sortRun, err = run("sort_run", body.SortRun); err != nil {
		return out, err
	}
	if out.decideRun, err = run("decide_run", body.DecideRun); err != nil {
		return out, err
	}
	if len(body.DailyLimitUsd) > 0 {
		var limit *float64
		if err := json.Unmarshal(body.DailyLimitUsd, &limit); err != nil {
			return out, problem.Invalid(problem.Field("daily_limit_usd", gen.InvalidFormat))
		}
		var m *int64
		if limit != nil {
			if *limit <= 0 || *limit > maxDailyLimit || math.IsNaN(*limit) {
				return out, problem.Invalid(problem.Field("daily_limit_usd", gen.OutOfRange))
			}
			m = micros(limit)
		}
		out.limit = &m
	}
	return out, nil
}

func (c turnChange) store(ctx context.Context, q *sqlcgen.Queries) error {
	if c.sortRun != nil {
		if err := q.SetOrchestratorSortRun(ctx, *c.sortRun); err != nil {
			return fmt.Errorf("set the run of the small model: %w", err)
		}
	}
	if c.decideRun != nil {
		if err := q.SetOrchestratorDecideRun(ctx, *c.decideRun); err != nil {
			return fmt.Errorf("set the run of the strong model: %w", err)
		}
	}
	if c.limit != nil {
		if err := q.SetOrchestratorDailyLimit(ctx, *c.limit); err != nil {
			return fmt.Errorf("set the daily limit: %w", err)
		}
	}
	return nil
}

// turnView fills what the page shows about the turns.
func (h *Handlers) turnView(ctx context.Context, q *sqlcgen.Queries, out *gen.Orchestrator) error {
	set, err := q.GetOrchestratorTurnSettings(ctx)
	if err != nil && !db.IsNoRows(err) {
		return fmt.Errorf("read the settings of the turns: %w", err)
	}
	if out.SortRun, err = workflow.ChoiceFromJSON(set.SortRun); err != nil {
		return fmt.Errorf("read the run of the small model: %w", err)
	}
	if out.DecideRun, err = workflow.ChoiceFromJSON(set.DecideRun); err != nil {
		return fmt.Errorf("read the run of the strong model: %w", err)
	}
	out.DailyLimitUsd = usd(set.DailyLimitMicros)
	reached, err := h.gate.svc.DailyLimitReached(ctx, q)
	if err != nil {
		return err
	}
	if reached {
		until := engine.DayStart(h.gate.svc.Now()).Add(24 * time.Hour)
		out.DailyLimitReachedUntil = &until
	}
	turn, err := q.GetOpenTurn(ctx)
	if err != nil && !db.IsNoRows(err) {
		return fmt.Errorf("read the open turn: %w", err)
	}
	out.TurnRunning = err == nil && turn.State != string(gen.TurnWaiting)
	// What a turn was about holds messages, notes and decisions, which the token
	// of an outside session does not read.
	outside := auth.IsOrchestrator(ctx)
	failed := []map[string]any{}
	rows, err := q.ListFailedEvents(ctx)
	if err != nil {
		return fmt.Errorf("list the failed events: %w", err)
	}
	for _, r := range rows {
		detail := ""
		if r.Detail != nil && !outside {
			detail = *r.Detail
		}
		failed = append(failed, map[string]any{"kind": r.Kind, "detail": detail, "at": r.UpdatedAt})
	}
	if err := remarshal(failed, &out.FailedEvents); err != nil {
		return err
	}
	last, err := q.GetLastFailedTurn(ctx)
	if db.IsNoRows(err) || (err == nil && last.State != string(gen.TurnFailed)) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the last turn: %w", err)
	}
	detail := ""
	if last.FailureDetail != nil && !outside {
		detail = *last.FailureDetail
	}
	return remarshal(map[string]any{"turn_id": last.ID, "detail": detail, "at": last.UpdatedAt}, &out.LastFailure)
}
