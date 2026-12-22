// SPDX-License-Identifier: Elastic-2.0

// Package usagestore keeps the usage of runs in the database: the requests and
// the sums at the run. It also keeps the samples of the host of a runner.
package usagestore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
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
	// CostMicros sums the requests that report a cost. It is complete only
	// when CostedRequests equals Requests.
	CostMicros int64
	// Models are the models that answered, sorted.
	Models []string
}

// Record stores the requests of a run and returns how many were new. A request
// the run reported before is skipped, so an export that arrives twice counts
// once.
func (s *Store) Record(ctx context.Context, runID uuid.UUID, events []usage.Event) (int64, error) {
	return record(ctx, s.q, runID, events)
}

func record(ctx context.Context, q *sqlcgen.Queries, runID uuid.UUID, events []usage.Event) (int64, error) {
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

// RecordRun stores the report of a runner for a run: the requests and the
// sums at the run, in one transaction. The sums are set once; a report that
// arrives again changes nothing. A report outside its limits is refused with
// ErrInvalid and nothing is stored.
func (s *Store) RecordRun(ctx context.Context, runID uuid.UUID, r usage.Report) error {
	if !r.Valid() {
		return ErrInvalid
	}
	models := r.Models
	if models == nil {
		models = []string{}
	}
	return db.InTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
		if _, err := record(ctx, q, runID, r.Events); err != nil {
			return err
		}
		if _, err := q.SetRunUsage(ctx, sqlcgen.SetRunUsageParams{
			ID: runID, Requests: &r.Requests, CostedRequests: &r.CostedRequests,
			InputTokens: &r.InputTokens, OutputTokens: &r.OutputTokens,
			CacheReadTokens: &r.CacheReadTokens, CacheCreationTokens: &r.CacheCreationTokens,
			CostMicros: &r.CostMicros, Models: models,
		}); err != nil {
			return fmt.Errorf("set the usage of the run: %w", err)
		}
		return nil
	})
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
