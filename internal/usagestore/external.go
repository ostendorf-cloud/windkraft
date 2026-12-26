// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
)

// Sessions says whose usage a report sums. The zero value is the runs alone, so
// a caller inside the server counts no session outside windkraft unless it asks.
type Sessions string

// The values of Sessions.
const (
	SessionsRuns Sessions = ""
	// SessionsAll adds the requests of external sessions to the runs.
	SessionsAll Sessions = "all"
	// SessionsExternal leaves the runs out.
	SessionsExternal Sessions = "external"
)

// ExternalKey is the key of external usage in the groups it has no key for:
// project, task and step.
const ExternalKey = "@external"

// An external request counts when it happened at most this long before now, and
// at most this long after it, as a clock can be wrong.
const (
	externalMaxAge   = MaxReportDays * 24 * time.Hour
	externalMaxAhead = 24 * time.Hour
	// runWindow is how far around a batch the requests of runs are compared with.
	runWindow = time.Hour
	// maxExternalTokens is the most tokens of one kind a reported request holds,
	// far above a real one. It is much lower than provider.MaxPricedTokens: these
	// requests stay, and a few hundred reports at that cap would make the sums of
	// the usage overflow for good.
	maxExternalTokens = 10_000_000
	// maxExternalModels is the most different models one computer reports, far
	// above what one uses. The reports of the usage have a row for each model, so
	// without a limit a leaked token could make them too large to read, also
	// after it is revoked.
	maxExternalModels = 50
)

// ExternalRequest is one request to a model that a computer reports.
type ExternalRequest struct {
	// RequestHash and SessionHash are SHA-256 hashes of the two IDs.
	RequestHash, SessionHash []byte
	Model                    string
	OccurredAt               time.Time
	InputTokens              int64
	OutputTokens             int64
	CacheReadTokens          int64
	// CacheWriteShort and CacheWriteLong are the tokens written to the cache for
	// 5 minutes and for 1 hour.
	CacheWriteShort, CacheWriteLong int64
}

// ExternalResult counts what became of the requests of a report. Known requests
// were stored before, by a computer or by a run.
type ExternalResult struct {
	Added, Known, Refused int64
}

// storedRequest is a request as InsertExternalRequests takes it.
type storedRequest struct {
	RequestHash          string    `json:"request_hash"`
	SessionHash          string    `json:"session_hash"`
	Model                string    `json:"model"`
	InputTokens          int64     `json:"input_tokens"`
	OutputTokens         int64     `json:"output_tokens"`
	CacheReadTokens      int64     `json:"cache_read_tokens"`
	CacheCreationTokens  int64     `json:"cache_creation_tokens"`
	CostMicros           *int64    `json:"cost_micros"`
	InputCostMicros      *int64    `json:"input_cost_micros"`
	OutputCostMicros     *int64    `json:"output_cost_micros"`
	CacheReadCostMicros  *int64    `json:"cache_read_cost_micros"`
	CacheWriteCostMicros *int64    `json:"cache_write_cost_micros"`
	CacheSavedMicros     *int64    `json:"cache_saved_micros"`
	OccurredAt           time.Time `json:"occurred_at"`
}

// accepted reports whether a request is stored: its time and counts are in range.
func (r ExternalRequest) accepted(now time.Time) bool {
	if r.OccurredAt.Before(now.Add(-externalMaxAge)) || r.OccurredAt.After(now.Add(externalMaxAhead)) {
		return false
	}
	for _, n := range []int64{r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteShort, r.CacheWriteLong} {
		if n < 0 || n > maxExternalTokens {
			return false
		}
	}
	return true
}

// priced turns a request into its row, with the cost at list price and its split
// for a model that has one.
func (r ExternalRequest) priced() storedRequest {
	out := storedRequest{
		RequestHash: hex.EncodeToString(r.RequestHash), SessionHash: hex.EncodeToString(r.SessionHash),
		Model: r.Model, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, CacheReadTokens: r.CacheReadTokens,
		CacheCreationTokens: r.CacheWriteShort + r.CacheWriteLong, OccurredAt: r.OccurredAt.UTC(),
	}
	cost, ok := provider.EstimateRequest(r.Model, r.OccurredAt, r.InputTokens, r.CacheReadTokens, r.CacheWriteShort, r.CacheWriteLong, r.OutputTokens)
	if !ok {
		return out
	}
	out.CostMicros = &cost
	s, ok := provider.SplitCost(r.Model, r.OccurredAt, r.InputTokens, r.CacheReadTokens, out.CacheCreationTokens, r.OutputTokens, cost)
	if !ok {
		return out
	}
	out.InputCostMicros, out.OutputCostMicros = &s.Input, &s.Output
	out.CacheReadCostMicros, out.CacheWriteCostMicros, out.CacheSavedMicros = &s.CacheRead, &s.CacheWrite, &s.Saved
	return out
}

// withinModels keeps the requests of the models a computer has already, and of
// further ones in their order until it has maxExternalModels.
func withinModels(rows []storedRequest, known []string) []storedRequest {
	models := make(map[string]bool, maxExternalModels)
	for _, m := range known {
		models[m] = true
	}
	out := make([]storedRequest, 0, len(rows))
	for _, r := range rows {
		if !models[r.Model] {
			if len(models) >= maxExternalModels {
				continue
			}
			models[r.Model] = true
		}
		out = append(out, r)
	}
	return out
}

// RecordExternal prices and stores the requests a computer reports and notes
// that it reported. A request that is stored already, or that a run of windkraft
// reported, counts as known.
func (s *Store) RecordExternal(ctx context.Context, reporterID uuid.UUID, now time.Time, requests []ExternalRequest) (ExternalResult, error) {
	var out ExternalResult
	rows := make([]storedRequest, 0, len(requests))
	first, last := time.Time{}, time.Time{}
	for _, r := range requests {
		if !r.accepted(now) {
			out.Refused++
			continue
		}
		rows = append(rows, r.priced())
		if first.IsZero() || r.OccurredAt.Before(first) {
			first = r.OccurredAt
		}
		if r.OccurredAt.After(last) {
			last = r.OccurredAt
		}
	}
	var within []storedRequest
	err := db.InTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		if len(rows) > 0 {
			if err := q.LockUsageReporter(ctx, reporterID); err != nil {
				return fmt.Errorf("lock the computer: %w", err)
			}
			models, err := q.ListExternalModels(ctx, reporterID)
			if err != nil {
				return fmt.Errorf("list the models of the computer: %w", err)
			}
			within = withinModels(rows, models)
			data, err := json.Marshal(within)
			if err != nil {
				return fmt.Errorf("encode the requests: %w", err)
			}
			n, err := q.InsertExternalRequests(ctx, sqlcgen.InsertExternalRequestsParams{
				ReporterID: reporterID, Requests: data, RangeStart: first.Add(-runWindow), RangeEnd: last.Add(runWindow),
			})
			if err != nil {
				return fmt.Errorf("store the external requests: %w", err)
			}
			out.Added = n
		}
		if err := q.TouchUsageReporter(ctx, sqlcgen.TouchUsageReporterParams{ID: reporterID, Now: now}); err != nil {
			return fmt.Errorf("note the report: %w", err)
		}
		return nil
	})
	if err != nil {
		return ExternalResult{}, err
	}
	out.Refused += int64(len(rows) - len(within))
	out.Known = int64(len(within)) - out.Added
	return out, nil
}

// external reports whether the external usage is part of the report. An external
// session has no project, so a project filter leaves none of it.
func (f Filter) external() bool { return f.Sessions != SessionsRuns && f.ProjectID == nil }

// runs reports whether the runs are part of the report.
func (f Filter) runs() bool { return f.Sessions != SessionsExternal }

// externalReportRows are the external requests of a range by day and key.
func (s *Store) externalReportRows(ctx context.Context, from, to time.Time, group Group, f Filter) ([]Row, error) {
	if !f.external() {
		return nil, nil
	}
	rows, err := s.q.ExternalUsageReportRows(ctx, sqlcgen.ExternalUsageReportRowsParams{
		GroupBy: string(group), RangeStart: from, RangeEnd: to, Account: f.Account,
	})
	if err != nil {
		return nil, fmt.Errorf("sum the external usage: %w", err)
	}
	out := make([]Row, 0, len(rows))
	for _, r := range rows {
		out = append(out, Row{
			Day: r.Day.Time.UTC(), Key: r.Key, Label: r.Label, Family: familyOf(group, r.Key, r.AccountFamily),
			Sums: Sums{
				Requests: r.Requests, CostedRequests: r.CostedRequests, EstimatedRequests: r.CostedRequests,
				InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
				CacheReadTokens: r.CacheReadTokens, CacheCreationTokens: r.CacheCreationTokens, CostMicros: r.CostMicros,
				SplitRequests: r.SplitRequests, InputCostMicros: r.InputCostMicros, OutputCostMicros: r.OutputCostMicros,
				CacheReadCostMicros: r.CacheReadCostMicros, CacheWriteCostMicros: r.CacheWriteCostMicros,
				CacheSavedMicros: r.CacheSavedMicros,
			},
		})
	}
	return out, nil
}

// externalSeriesPoints are the external requests of a range by bucket and key.
func (s *Store) externalSeriesPoints(ctx context.Context, from, to time.Time, size time.Duration, group Group, f Filter) ([]SeriesPoint, error) {
	if !f.external() {
		return nil, nil
	}
	rows, err := s.q.ExternalUsageSeriesRows(ctx, sqlcgen.ExternalUsageSeriesRowsParams{
		Bucket:  pgtype.Interval{Microseconds: size.Microseconds(), Valid: true},
		GroupBy: string(group), RangeStart: from, RangeEnd: to, Account: f.Account,
	})
	if err != nil {
		return nil, fmt.Errorf("sum the external usage over time: %w", err)
	}
	out := make([]SeriesPoint, 0, len(rows))
	for _, r := range rows {
		out = append(out, SeriesPoint{
			Start: r.BucketStart.UTC(), Key: r.Key, Label: r.Label, Family: familyOf(group, r.Key, r.AccountFamily),
			Sums: Sums{
				Requests: r.Requests, CostedRequests: r.CostedRequests, EstimatedRequests: r.CostedRequests,
				InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
				CacheReadTokens: r.CacheReadTokens, CacheCreationTokens: r.CacheCreationTokens, CostMicros: r.CostMicros,
				SplitRequests: r.SplitRequests, InputCostMicros: r.InputCostMicros, OutputCostMicros: r.OutputCostMicros,
				CacheReadCostMicros: r.CacheReadCostMicros, CacheWriteCostMicros: r.CacheWriteCostMicros,
				CacheSavedMicros: r.CacheSavedMicros,
			},
		})
	}
	return out, nil
}

// merge adds each row of more to the row of rows with the same time and key, or
// appends it, and orders the result by time.
func merge[T any](rows, more []T, at func(T) (time.Time, string), add func(into *T, from T)) []T {
	if len(more) == 0 {
		return rows
	}
	type slot struct {
		start time.Time
		key   string
	}
	index := make(map[slot]int, len(rows))
	for i, r := range rows {
		start, key := at(r)
		index[slot{start, key}] = i
	}
	for _, r := range more {
		start, key := at(r)
		if i, ok := index[slot{start, key}]; ok {
			add(&rows[i], r)
			continue
		}
		rows = append(rows, r)
	}
	slices.SortStableFunc(rows, func(a, b T) int {
		x, _ := at(a)
		y, _ := at(b)
		return x.Compare(y)
	})
	return rows
}

// ExternalRow is the usage of the external sessions of one name, account and
// model.
type ExternalRow struct {
	Name, Account, Model string
	Sessions             int64
	LastRequestAt        time.Time
	Sums
}

// ExternalReport is the usage of the external sessions of a range.
type ExternalReport struct {
	Rows   []ExternalRow
	Totals Sums
	// Sessions counts each session of the range once, whatever its models.
	Sessions int64
}

// External sums the requests of external sessions in [from, to), by name,
// account and model, most tokens first. A range that is empty or longer than
// MaxReportDays gives ErrInvalid.
func (s *Store) External(ctx context.Context, from, to time.Time, account *string) (ExternalReport, error) {
	from, to = from.UTC(), to.UTC()
	if !from.Before(to) {
		return ExternalReport{}, invalid("from is not before to")
	}
	if to.Sub(from) > MaxReportDays*24*time.Hour {
		return ExternalReport{}, invalid("the range is longer than %d days", MaxReportDays)
	}
	rows, err := s.q.ExternalSessionUsage(ctx, sqlcgen.ExternalSessionUsageParams{RangeStart: from, RangeEnd: to, Account: account})
	if err != nil {
		return ExternalReport{}, fmt.Errorf("sum the external sessions: %w", err)
	}
	out := ExternalReport{Rows: make([]ExternalRow, 0, len(rows))}
	for _, r := range rows {
		row := ExternalRow{
			Name: r.Name, Account: r.Account, Model: r.Model, Sessions: r.Sessions, LastRequestAt: r.LastRequestAt.UTC(),
			Sums: Sums{
				Requests: r.Requests, CostedRequests: r.CostedRequests, EstimatedRequests: r.CostedRequests,
				InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
				CacheReadTokens: r.CacheReadTokens, CacheCreationTokens: r.CacheCreationTokens, CostMicros: r.CostMicros,
				SplitRequests: r.SplitRequests, InputCostMicros: r.InputCostMicros, OutputCostMicros: r.OutputCostMicros,
				CacheReadCostMicros: r.CacheReadCostMicros, CacheWriteCostMicros: r.CacheWriteCostMicros,
				CacheSavedMicros: r.CacheSavedMicros,
			},
		}
		out.Rows = append(out.Rows, row)
		out.Totals.add(row.Sums)
	}
	out.Sessions, err = s.q.CountExternalSessions(ctx, sqlcgen.CountExternalSessionsParams{RangeStart: from, RangeEnd: to, Account: account})
	if err != nil {
		return ExternalReport{}, fmt.Errorf("count the external sessions: %w", err)
	}
	return out, nil
}
