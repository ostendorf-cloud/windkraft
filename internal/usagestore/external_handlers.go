// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// sessionsOf reads the parameter sessions. The default is all.
func sessionsOf(v *gen.UsageSessions) Sessions {
	if v == nil {
		return SessionsAll
	}
	switch *v {
	case gen.UsageSessionsRuns:
		return SessionsRuns
	case gen.UsageSessionsExternal:
		return SessionsExternal
	case gen.UsageSessionsAll:
	}
	return SessionsAll
}

// daysOf is the range of days of a report: the given ones, else the last days
// until today. Both ends are inclusive.
func (h *Handlers) daysOf(from, to *openapi_types.Date) (first, last time.Time) {
	last = DayStart(h.now())
	if to != nil {
		last = to.UTC()
	}
	first = last.AddDate(0, 0, -(defaultReportDays - 1))
	if from != nil {
		first = from.UTC()
	}
	return first, last
}

// ReportExternalUsage stores what a computer reports.
func (h *Handlers) ReportExternalUsage(ctx context.Context, req gen.ReportExternalUsageRequestObject) (gen.ReportExternalUsageResponseObject, error) {
	reporter, ok := auth.UsageReporterFrom(ctx)
	if !ok {
		return nil, problem.ErrUnauthenticated
	}
	requests := make([]ExternalRequest, 0, len(req.Body.Requests))
	for i, r := range req.Body.Requests {
		request, err := hex.DecodeString(r.RequestHash)
		if err != nil {
			return nil, problem.Invalid(problem.Field(fmt.Sprintf("requests.%d.request_hash", i), gen.InvalidFormat))
		}
		session, err := hex.DecodeString(r.SessionHash)
		if err != nil {
			return nil, problem.Invalid(problem.Field(fmt.Sprintf("requests.%d.session_hash", i), gen.InvalidFormat))
		}
		requests = append(requests, ExternalRequest{
			RequestHash: request, SessionHash: session, Model: r.Model, OccurredAt: r.OccurredAt,
			InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, CacheReadTokens: r.CacheReadTokens,
			CacheWriteShort: r.CacheWriteShortTokens, CacheWriteLong: r.CacheWriteLongTokens,
		})
	}
	res, err := h.store.RecordExternal(ctx, reporter.ID, h.now(), requests)
	if err != nil {
		return nil, fmt.Errorf("record the external usage: %w", err)
	}
	return gen.ReportExternalUsage200JSONResponse{
		Name: reporter.Name, Account: reporter.Account, Added: res.Added, Known: res.Known, Refused: res.Refused,
	}, nil
}

// GetExternalUsage reports the usage of the external sessions.
func (h *Handlers) GetExternalUsage(ctx context.Context, req gen.GetExternalUsageRequestObject) (gen.GetExternalUsageResponseObject, error) {
	first, last := h.daysOf(req.Params.From, req.Params.To)
	f, err := filterOf(nil, req.Params.Account)
	if err != nil {
		return nil, err
	}
	rep, err := h.store.External(ctx, first, last.AddDate(0, 0, 1), f.Account)
	if errors.Is(err, ErrInvalid) {
		return nil, problem.Invalid(problem.FieldWithDetail("from", gen.OutOfRange, err.Error()))
	}
	if err != nil {
		return nil, fmt.Errorf("report the external usage: %w", err)
	}
	t := ToSums(rep.Totals)
	out := gen.ExternalUsageReport{
		From: openapi_types.Date{Time: first}, To: openapi_types.Date{Time: last}, Approximate: true,
		Rows: make([]gen.ExternalUsageRow, 0, len(rep.Rows)),
		Totals: gen.ExternalUsageTotals{
			Runs: t.Runs, Requests: t.Requests, CostedRequests: t.CostedRequests, EstimatedRequests: t.EstimatedRequests,
			InputTokens: t.InputTokens, OutputTokens: t.OutputTokens, CacheReadTokens: t.CacheReadTokens,
			CacheCreationTokens: t.CacheCreationTokens, CostUsd: t.CostUsd, RunSeconds: t.RunSeconds,
			CacheShare: t.CacheShare, SplitRequests: t.SplitRequests, CostByKind: t.CostByKind, CacheSavedUsd: t.CacheSavedUsd,
			Sessions: rep.Sessions,
		},
	}
	for _, r := range rep.Rows {
		s := ToSums(r.Sums)
		out.Rows = append(out.Rows, gen.ExternalUsageRow{
			Runs: s.Runs, Requests: s.Requests, CostedRequests: s.CostedRequests, EstimatedRequests: s.EstimatedRequests,
			InputTokens: s.InputTokens, OutputTokens: s.OutputTokens, CacheReadTokens: s.CacheReadTokens,
			CacheCreationTokens: s.CacheCreationTokens, CostUsd: s.CostUsd, RunSeconds: s.RunSeconds,
			CacheShare: s.CacheShare, SplitRequests: s.SplitRequests, CostByKind: s.CostByKind, CacheSavedUsd: s.CacheSavedUsd,
			Name: r.Name, Account: r.Account, Model: r.Model, Sessions: r.Sessions, LastRequestAt: r.LastRequestAt,
		})
	}
	return gen.GetExternalUsage200JSONResponse(out), nil
}
