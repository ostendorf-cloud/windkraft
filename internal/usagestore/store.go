// SPDX-License-Identifier: Elastic-2.0

// Package usagestore keeps the usage of runs in the database: the requests and
// the sums at the run. It also keeps the samples of the host of a runner.
package usagestore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

// ErrInvalid says a report is outside its limits.
var ErrInvalid = errors.New("the usage report is not valid")

// expirePage is how many requests or samples one delete removes.
const expirePage = 1000

// Store keeps the requests of runs and the samples of runners.
type Store struct {
	pool *pgxpool.Pool
	q    *sqlcgen.Queries
}

// New returns a store on a pool.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool, q: sqlcgen.New(pool)} }

// Totals are the sums of the stored requests of one run.
type Totals struct {
	Requests            int64
	CostedRequests      int64
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	// CostMicros sums the requests that have a cost, reported or estimated. It is complete only
	// when CostedRequests equals Requests.
	CostMicros int64
	// Models are the models that answered, sorted.
	Models []string
}

// Record stores the requests of a run and returns how many were new. A request
// the run reported before is skipped, so an export that arrives twice counts
// once. A request without a cost stays without one: RecordRun estimates it.
func (s *Store) Record(ctx context.Context, runID uuid.UUID, events []usage.Event) (int64, error) {
	rows := make([]storedEvent, len(events))
	for i, e := range events {
		rows[i] = storedEvent{Event: e}
	}
	return record(ctx, s.q, runID, rows)
}

// storedEvent is a request as the table holds it. The marker is not part of
// usage.Event, so a runner cannot send it.
type storedEvent struct {
	usage.Event
	CostEstimated bool `json:"cost_estimated"`
}

// estimate fills the cost of each request that has none and a model with a
// price, at the time of the request. It returns the rows to store, the sum of
// the estimates and their number. It does not change the events.
func estimate(events []usage.Event) (rows []storedEvent, micros, requests int64) {
	rows = make([]storedEvent, len(events))
	for i, e := range events {
		rows[i] = storedEvent{Event: e}
		if e.CostMicros != nil {
			continue
		}
		cost, ok := provider.EstimateCost(e.Model, e.OccurredAt, e.InputTokens, e.CacheReadTokens, e.CacheCreationTokens, e.OutputTokens)
		if !ok {
			continue
		}
		rows[i].CostMicros, rows[i].CostEstimated = &cost, true
		micros = addSat(micros, cost)
		requests++
	}
	return rows, micros, requests
}

// addSat adds two numbers that are not negative and stops at the largest one.
func addSat(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func record(ctx context.Context, q *sqlcgen.Queries, runID uuid.UUID, events []storedEvent) (int64, error) {
	if len(events) == 0 {
		return 0, nil
	}
	data, err := json.Marshal(events)
	if err != nil {
		return 0, fmt.Errorf("encode the requests: %w", err)
	}
	n, err := q.InsertUsageEvents(ctx, sqlcgen.InsertUsageEventsParams{RunID: runID, Events: data})
	if err != nil {
		return 0, fmt.Errorf("store the requests of the run: %w", err)
	}
	return n, nil
}

// split splits the cost of each request that has one into its kinds of tokens,
// at the list price of its model, and adds the parts up. A request of a model
// without a price is left out.
func split(rows []storedEvent) (sum provider.Split, requests int64) {
	for _, e := range rows {
		if e.CostMicros == nil {
			continue
		}
		s, ok := provider.SplitCost(e.Model, e.OccurredAt, e.InputTokens, e.CacheReadTokens, e.CacheCreationTokens, e.OutputTokens, *e.CostMicros)
		if !ok {
			continue
		}
		sum.Input = addSat(sum.Input, s.Input)
		sum.Output = addSat(sum.Output, s.Output)
		sum.CacheRead = addSat(sum.CacheRead, s.CacheRead)
		sum.CacheWrite = addSat(sum.CacheWrite, s.CacheWrite)
		if s.Saved < 0 {
			sum.Saved = max(sum.Saved, math.MinInt64-s.Saved) + s.Saved
		} else {
			sum.Saved = min(sum.Saved, math.MaxInt64-s.Saved) + s.Saved
		}
		requests++
	}
	return sum, requests
}

// RecordRun stores the report of a runner for a run: the requests and the
// sums at the run, in one transaction. A request without a cost gets one from
// the list price of its model, and the sums count it as estimated. The sums are
// set once; a report that arrives again changes nothing. A report outside its limits is refused with
// ErrInvalid and nothing is stored.
func (s *Store) RecordRun(ctx context.Context, runID uuid.UUID, r usage.Report) error {
	if !r.Valid() {
		return ErrInvalid
	}
	models := r.Models
	if models == nil {
		models = []string{}
	}
	rows, micros, estimated := estimate(r.Events)
	// The costed requests never exceed the requests of the run.
	estimated = min(estimated, r.Requests-r.CostedRequests)
	costed := r.CostedRequests + estimated
	cost := addSat(r.CostMicros, micros)
	parts, splitRequests := split(rows)
	return db.InTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		if _, err := record(ctx, q, runID, rows); err != nil {
			return err
		}
		if _, err := q.SetRunUsage(ctx, sqlcgen.SetRunUsageParams{
			ID: runID, Requests: &r.Requests, CostedRequests: &costed,
			InputTokens: &r.InputTokens, OutputTokens: &r.OutputTokens,
			CacheReadTokens: &r.CacheReadTokens, CacheCreationTokens: &r.CacheCreationTokens,
			CostMicros: &cost, EstimatedRequests: &estimated, Models: models,
			SplitRequests: &splitRequests, InputCostMicros: &parts.Input, OutputCostMicros: &parts.Output,
			CacheReadCostMicros: &parts.CacheRead, CacheWriteCostMicros: &parts.CacheWrite, CacheSavedMicros: &parts.Saved,
		}); err != nil {
			return fmt.Errorf("set the usage of the run: %w", err)
		}
		return nil
	})
}

// RecordContext stores the size of the brief, the plugins and the skills a
// runner reports for a run. A value outside its limits is stored as unknown and
// returned by name, so one bad value does not touch the others. The values are
// set once; a report that arrives again changes nothing.
func (s *Store) RecordContext(ctx context.Context, runID uuid.UUID, c wire.RunContext) ([]string, error) {
	var invalid []string
	params := sqlcgen.SetRunContextParams{ID: runID}
	if wire.ValidBriefBytes(c.BriefBytes) {
		params.BriefBytes = c.BriefBytes
	} else {
		invalid = append(invalid, "brief_bytes")
	}
	switch {
	case !wire.ValidPlugins(c.Plugins):
		invalid = append(invalid, "plugins")
	case c.Plugins != nil:
		data, err := json.Marshal(c.Plugins)
		if err != nil {
			return invalid, fmt.Errorf("encode the plugins: %w", err)
		}
		params.Plugins = data
	}
	if wire.ValidSkills(c.Skills) {
		params.Skills = c.Skills
	} else {
		invalid = append(invalid, "skills")
	}
	if c.Reading != nil {
		if c.Reading.Valid(params.BriefBytes) && c.Reading.Consistent(c.Plugins) {
			data, err := json.Marshal(c.Reading)
			if err != nil {
				return invalid, fmt.Errorf("encode reading statistics: %w", err)
			}
			params.ReadingStats = data
		} else {
			invalid = append(invalid, "reading_stats")
		}
	}
	if _, err := s.q.SetRunContext(ctx, params); err != nil {
		return invalid, fmt.Errorf("set what the run started with: %w", err)
	}
	return invalid, nil
}

// Expire deletes the requests, the samples of runners and the history that are
// older than a time, and returns how many rows it deleted in all. The sums at
// the runs stay, and so do the open stays of tasks and the newest slots of each
// runner: they are the current value.
func (s *Store) Expire(ctx context.Context, before time.Time) (int64, error) {
	var total int64
	for {
		n, err := s.q.ExpireUsageEvents(ctx, sqlcgen.ExpireUsageEventsParams{Before: before, PageSize: expirePage})
		if err != nil {
			return total, fmt.Errorf("delete expired requests: %w", err)
		}
		total += n
		if n < expirePage {
			break
		}
	}
	n, err := s.expireSamples(ctx, before)
	total += n
	if err != nil {
		return total, err
	}
	n, err = s.expireHistory(ctx, before)
	return total + n, err
}

func (s *Store) expireHistory(ctx context.Context, before time.Time) (int64, error) {
	deletes := []func() (int64, error){
		func() (int64, error) {
			return s.q.ExpireTaskStays(ctx, sqlcgen.ExpireTaskStaysParams{Before: before, PageSize: expirePage})
		},
		func() (int64, error) {
			return s.q.ExpireSlotChanges(ctx, sqlcgen.ExpireSlotChangesParams{Before: before, PageSize: expirePage})
		},
		func() (int64, error) {
			return s.q.ExpireLimitReadings(ctx, sqlcgen.ExpireLimitReadingsParams{Before: before, PageSize: expirePage})
		},
	}
	var total int64
	for _, del := range deletes {
		for {
			n, err := del()
			if err != nil {
				return total, fmt.Errorf("delete expired history: %w", err)
			}
			total += n
			if n < expirePage {
				break
			}
		}
	}
	return total, nil
}

// Totals returns the sums of the stored requests of a run. A run without
// requests has all zeros.
func (s *Store) Totals(ctx context.Context, runID uuid.UUID) (Totals, error) {
	sum, err := s.q.SumUsageByRun(ctx, runID)
	if err != nil {
		return Totals{}, fmt.Errorf("sum the requests of the run: %w", err)
	}
	models, err := s.q.ListUsageModelsByRun(ctx, runID)
	if err != nil {
		return Totals{}, fmt.Errorf("list the models of the run: %w", err)
	}
	return Totals{
		Requests:            sum.Requests,
		CostedRequests:      sum.CostedRequests,
		InputTokens:         sum.InputTokens,
		OutputTokens:        sum.OutputTokens,
		CacheReadTokens:     sum.CacheReadTokens,
		CacheCreationTokens: sum.CacheCreationTokens,
		CostMicros:          sum.CostMicros,
		Models:              models,
	}, nil
}
