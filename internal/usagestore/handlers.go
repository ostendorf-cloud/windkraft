// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// defaultReportDays is how many days a report covers when the caller gives no range.
const defaultReportDays = 30

// Handlers implements the usage and budget operations of the contract.
type Handlers struct {
	store *Store
	now   func() time.Time
}

// NewHandlers returns the handlers on a store. A nil clock is the system clock.
func NewHandlers(store *Store, now func() time.Time) *Handlers {
	if now == nil {
		now = time.Now
	}
	return &Handlers{store: store, now: now}
}

func usd(micros int64) float64 { return float64(micros) / 1e6 }

func toMicros(v float64) int64 { return int64(math.Round(v * 1e6)) }

func toSums(s Sums) gen.UsageSums {
	return gen.UsageSums{
		Runs: s.Runs, Requests: s.Requests, CostedRequests: s.CostedRequests,
		InputTokens: s.InputTokens, OutputTokens: s.OutputTokens,
		CacheReadTokens: s.CacheReadTokens, CacheCreationTokens: s.CacheCreationTokens,
		CostUsd: usd(s.CostMicros),
	}
}

// GetUsage reports the usage of the runs by day.
func (h *Handlers) GetUsage(ctx context.Context, req gen.GetUsageRequestObject) (gen.GetUsageResponseObject, error) {
	today := h.now().UTC()
	last := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	if req.Params.To != nil {
		last = req.Params.To.UTC()
	}
	first := last.AddDate(0, 0, -(defaultReportDays - 1))
	if req.Params.From != nil {
		first = req.Params.From.UTC()
	}
	var group Group
	if req.Params.GroupBy != nil {
		group = Group(*req.Params.GroupBy)
	}
	// The last day is inclusive, the range of the store is half open.
	rep, err := h.store.Report(ctx, first, last.AddDate(0, 0, 1), group)
	if errors.Is(err, ErrInvalid) {
		return nil, problem.Invalid(problem.FieldWithDetail("from", gen.OutOfRange, err.Error()))
	}
	if err != nil {
		return nil, fmt.Errorf("report the usage: %w", err)
	}
	out := gen.UsageReport{
		From: openapi_types.Date{Time: first}, To: openapi_types.Date{Time: last},
		Approximate: true, Rows: make([]gen.UsageReportRow, 0, len(rep.Rows)), Totals: toSums(rep.Totals),
	}
	if group != GroupNone {
		g := gen.UsageReportGroupBy(group)
		out.GroupBy = &g
	}
	for _, r := range rep.Rows {
		row := gen.UsageReportRow{
			Day: openapi_types.Date{Time: r.Day}, Runs: r.Runs, Requests: r.Requests,
			CostedRequests: r.CostedRequests, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
			CacheReadTokens: r.CacheReadTokens, CacheCreationTokens: r.CacheCreationTokens,
			CostUsd: usd(r.CostMicros),
		}
		if group != GroupNone {
			key, label := r.Key, r.Label
			row.Key, row.Label = &key, &label
		}
		out.Rows = append(out.Rows, row)
	}
	return gen.GetUsage200JSONResponse(out), nil
}

func (h *Handlers) budgets(ctx context.Context) ([]gen.Budget, error) {
	now := h.now()
	bs, err := h.store.Budgets(ctx, now)
	if err != nil {
		return nil, err
	}
	out := make([]gen.Budget, 0, len(bs))
	for _, b := range bs {
		out = append(out, gen.Budget{
			Account: b.Account, MonthlyUsd: usd(b.MonthlyMicros), SpentUsd: usd(b.SpentMicros),
			PeriodStart: MonthStart(now), Exceeded: b.Exceeded(),
		})
	}
	return out, nil
}

// ListBudgets returns the budgets with their spend in the current month.
func (h *Handlers) ListBudgets(ctx context.Context, _ gen.ListBudgetsRequestObject) (gen.ListBudgetsResponseObject, error) {
	out, err := h.budgets(ctx)
	if err != nil {
		return nil, err
	}
	return gen.ListBudgets200JSONResponse(out), nil
}

// ReplaceBudgets replaces the budgets.
func (h *Handlers) ReplaceBudgets(ctx context.Context, req gen.ReplaceBudgetsRequestObject) (gen.ReplaceBudgetsResponseObject, error) {
	var list []Budget
	for _, b := range *req.Body {
		list = append(list, Budget{Account: b.Account, MonthlyMicros: toMicros(b.MonthlyUsd)})
	}
	if err := h.store.ReplaceBudgets(ctx, list); err != nil {
		if errors.Is(err, ErrInvalid) {
			return nil, problem.Invalid(problem.FieldWithDetail("body", gen.InvalidFormat, err.Error()))
		}
		return nil, err
	}
	out, err := h.budgets(ctx)
	if err != nil {
		return nil, err
	}
	return gen.ReplaceBudgets200JSONResponse(out), nil
}
