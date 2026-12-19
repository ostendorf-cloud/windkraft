// SPDX-License-Identifier: Elastic-2.0

package usage

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// Store keeps the requests of runs.
type Store struct {
	q *sqlcgen.Queries
}

// NewStore returns a store on a pool or a transaction.
func NewStore(db sqlcgen.DBTX) *Store { return &Store{q: sqlcgen.New(db)} }

// Totals are the sums of the requests of one run.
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
func (s *Store) Record(ctx context.Context, runID uuid.UUID, events []Event) (int64, error) {
	if len(events) == 0 {
		return 0, nil
	}
	data, err := json.Marshal(events)
	if err != nil {
		return 0, fmt.Errorf("encode the requests: %w", err)
	}
	n, err := s.q.InsertUsageEvents(ctx, sqlcgen.InsertUsageEventsParams{RunID: runID, Events: data})
	if err != nil {
		return 0, fmt.Errorf("store the requests of the run: %w", err)
	}
	return n, nil
}

// Totals returns the sums of a run. A run without requests has all zeros.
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
