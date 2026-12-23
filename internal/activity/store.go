// SPDX-License-Identifier: Elastic-2.0

// Package activity reports how many runs were live over time, how they ended
// and what holds the work up. The reports of runs read only the runs, so they
// answer for the past too. What holds the work up needs the recorded history.
package activity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// The bounds of a report.
const (
	maxRange    = 366 * 24 * time.Hour
	maxBuckets  = 1000
	maxTimeouts = 20
)

// errInvalid says a report is outside its bounds.
var errInvalid = errors.New("the run report is not valid")

// bucketSizes are the sizes a bucket can have.
var bucketSizes = map[string]time.Duration{
	"5m": 5 * time.Minute, "15m": 15 * time.Minute, "1h": time.Hour, "6h": 6 * time.Hour, "1d": 24 * time.Hour,
}

// Filter narrows the runs of a report. A nil field does not narrow.
type Filter struct {
	ProjectID *uuid.UUID
	Account   *string
	RunnerID  *uuid.UUID
}

// Span is the half open range of a report and the size of its buckets.
type Span struct {
	From, To time.Time
	Bucket   string
}

// size returns the length of a bucket, or an error for a range the report
// does not take.
func (s Span) size() (time.Duration, error) {
	size := bucketSizes[s.Bucket]
	switch {
	case size == 0:
		return 0, fmt.Errorf("%w: unknown bucket %q", errInvalid, s.Bucket)
	case !s.From.Before(s.To):
		return 0, fmt.Errorf("%w: from is not before to", errInvalid)
	case s.To.Sub(s.From) > maxRange:
		return 0, fmt.Errorf("%w: the range is longer than %d days", errInvalid, int(maxRange/(24*time.Hour)))
	case (s.To.Sub(s.From)+size-1)/size > maxBuckets:
		return 0, fmt.Errorf("%w: the range has more than %d buckets: use a larger bucket", errInvalid, maxBuckets)
	}
	return size, nil
}

// Store reads the reports.
type Store struct {
	q         *sqlcgen.Queries
	retention time.Duration
}

// New returns a store on a pool. retention is how long the history is kept,
// and 0 keeps all of it.
func New(pool *pgxpool.Pool, retention time.Duration) *Store {
	return &Store{q: sqlcgen.New(pool), retention: retention}
}

// Activity reports the runs that were live in the span, split by the group. A
// live run counts until now.
func (s *Store) Activity(ctx context.Context, span Span, group gen.RunGroupBy, f Filter, now time.Time) (gen.RunActivity, error) {
	size, err := span.size()
	if err != nil {
		return gen.RunActivity{}, err
	}
	if !group.Valid() {
		return gen.RunActivity{}, fmt.Errorf("%w: unknown group %q", errInvalid, group)
	}
	from, to := span.From.UTC(), span.To.UTC()
	rows, err := s.q.ListRunsLiveInRange(ctx, sqlcgen.ListRunsLiveInRangeParams{
		GroupBy: string(group), RangeStart: from, RangeEnd: to,
		ProjectID: f.ProjectID, Account: f.Account, RunnerID: f.RunnerID,
	})
	if err != nil {
		return gen.RunActivity{}, fmt.Errorf("list the live runs: %w", err)
	}
	// Nothing is live after now, so a range that reaches ahead ends there.
	end := to
	if now.Before(end) {
		end = now.UTC()
	}
	intervals := make([]interval, 0, len(rows))
	for _, r := range rows {
		i := interval{key: r.Key, label: r.Label, from: r.CreatedAt.UTC(), to: end}
		if r.EndedAt != nil && r.EndedAt.Before(end) {
			i.to = r.EndedAt.UTC()
		}
		if i.from.Before(from) {
			i.from = from
		}
		if i.from.Before(i.to) {
			intervals = append(intervals, i)
		}
	}
	buckets, points := load(intervals, grid{from: from, end: end, size: size})
	return gen.RunActivity{
		From: from, To: to, Bucket: gen.RunActivityBucket(span.Bucket), GroupBy: group,
		Buckets: buckets, Points: points,
	}, nil
}

// Endings reports how the runs that ended in the span ended.
func (s *Store) Endings(ctx context.Context, span Span, f Filter) (gen.RunEndings, error) {
	size, err := span.size()
	if err != nil {
		return gen.RunEndings{}, err
	}
	from, to := span.From.UTC(), span.To.UTC()
	rows, err := s.q.CountRunEndings(ctx, sqlcgen.CountRunEndingsParams{
		Bucket:     pgtype.Interval{Microseconds: size.Microseconds(), Valid: true},
		RangeStart: from, RangeEnd: to, ProjectID: f.ProjectID, Account: f.Account, RunnerID: f.RunnerID,
	})
	if err != nil {
		return gen.RunEndings{}, fmt.Errorf("count the ended runs: %w", err)
	}
	out := gen.RunEndings{
		From: from, To: to, Bucket: gen.RunEndingsBucket(span.Bucket),
		Points: []gen.RunEndingPoint{}, Timeouts: []gen.TimedOutRun{},
	}
	steps := map[uuid.UUID][]gen.Step{}
	for _, r := range rows {
		var wf []gen.Step
		if r.RevisionID != nil {
			if wf, err = s.steps(ctx, steps, *r.RevisionID); err != nil {
				return gen.RunEndings{}, err
			}
		}
		if n := len(out.Points); n == 0 || !out.Points[n-1].Start.Equal(r.BucketStart) {
			out.Points = append(out.Points, gen.RunEndingPoint{Start: r.BucketStart.UTC()})
		}
		p := &out.Points[len(out.Points)-1]
		switch ending(wf, r.StepKey, r.State, r.Failure, r.Outcome) {
		case endingDone:
			p.Done += r.Runs
			out.Totals.Done += r.Runs
		case endingSentBack:
			p.SentBack += r.Runs
			out.Totals.SentBack += r.Runs
		case endingFailed:
			p.Failed += r.Runs
			out.Totals.Failed += r.Runs
		case endingTimeout:
			p.Timeout += r.Runs
			out.Totals.Timeout += r.Runs
		case endingOther:
			p.Other += r.Runs
			out.Totals.Other += r.Runs
		}
	}
	timeouts, err := s.q.ListTimedOutRuns(ctx, sqlcgen.ListTimedOutRunsParams{
		RangeStart: from, RangeEnd: to, ProjectID: f.ProjectID, Account: f.Account, RunnerID: f.RunnerID, PageSize: maxTimeouts,
	})
	if err != nil {
		return gen.RunEndings{}, fmt.Errorf("list the runs that timed out: %w", err)
	}
	for _, r := range timeouts {
		out.Timeouts = append(out.Timeouts, gen.TimedOutRun{
			RunId: r.RunID, SessionId: r.SessionID, TaskNumber: r.TaskNumber, TaskTitle: r.TaskTitle,
			StepKey: r.StepKey, StepName: r.StepName, RunnerId: r.RunnerID, RunnerName: r.RunnerName,
			EndedAt: r.EndedAt.UTC(), RunSeconds: r.EndedAt.Sub(r.CreatedAt).Seconds(),
		})
	}
	return out, nil
}

// steps returns the steps of a revision, cached for one report.
func (s *Store) steps(ctx context.Context, cache map[uuid.UUID][]gen.Step, revision uuid.UUID) ([]gen.Step, error) {
	if steps, ok := cache[revision]; ok {
		return steps, nil
	}
	version, err := workflow.ByRevision(ctx, s.q, revision)
	if err != nil {
		return nil, err
	}
	cache[revision] = version.Steps
	return version.Steps, nil
}

type endingKind int

const (
	endingDone endingKind = iota
	endingSentBack
	endingFailed
	endingTimeout
	endingOther
)

// ending puts an ended run into exactly one kind. steps is the workflow of the
// run as it is now, nil for a run without a task.
func ending(steps []gen.Step, stepKey, state, failure, outcome string) endingKind {
	switch {
	case failure == "timeout":
		return endingTimeout
	case state == "stopped" || failure == "usage_limit" || outcome == "blocked":
		return endingOther
	case state != "succeeded":
		return endingFailed
	}
	if _, back := engine.EarlierTarget(steps, stepKey, outcome); back {
		return endingSentBack
	}
	return endingDone
}
