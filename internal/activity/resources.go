// SPDX-License-Identifier: Elastic-2.0

package activity

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// runnerInfo is a runner of the reports.
type runnerInfo struct {
	name    string
	deleted *time.Time
}

func (s *Store) runners(ctx context.Context) (map[uuid.UUID]runnerInfo, error) {
	rows, err := s.q.ListRunnersForActivity(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the runners: %w", err)
	}
	out := map[uuid.UUID]runnerInfo{}
	for _, r := range rows {
		out[r.ID] = runnerInfo{name: r.Name, deleted: r.DeletedAt}
	}
	return out, nil
}

// slotStep is the slots of a runner from a moment on.
type slotStep struct {
	at    time.Time
	slots int
}

// slotSteps turns the recorded changes into the slots of each runner over time:
// the sum over its programs, 0 for a disabled and for a deleted runner.
func (s *Store) slotSteps(ctx context.Context, to time.Time, runners map[uuid.UUID]runnerInfo) (map[uuid.UUID][]slotStep, error) {
	rows, err := s.q.ListSlotChanges(ctx, to)
	if err != nil {
		return nil, fmt.Errorf("list the changes of slots: %w", err)
	}
	programs := map[uuid.UUID]map[string]int{}
	out := map[uuid.UUID][]slotStep{}
	for _, r := range rows {
		own := programs[r.RunnerID]
		if own == nil {
			own = map[string]int{}
			programs[r.RunnerID] = own
		}
		own[r.AgentType] = 0
		if r.Enabled {
			own[r.AgentType] = int(r.Slots)
		}
		step := slotStep{at: r.ChangedAt.UTC()}
		for _, n := range own {
			step.slots += n
		}
		// The programs of one change are written at one moment.
		if steps := out[r.RunnerID]; len(steps) > 0 && steps[len(steps)-1].at.Equal(step.at) {
			steps[len(steps)-1] = step
		} else {
			out[r.RunnerID] = append(steps, step)
		}
	}
	for id, r := range runners {
		if r.deleted == nil || len(out[id]) == 0 {
			continue
		}
		at := r.deleted.UTC()
		kept := slices.DeleteFunc(out[id], func(x slotStep) bool { return !x.at.Before(at) })
		out[id] = append(kept, slotStep{at: at})
	}
	return out, nil
}

// slotsAt is the slots in effect just before at, false before the first record.
func slotsAt(steps []slotStep, at time.Time) (int, bool) {
	n, _ := slices.BinarySearchFunc(steps, at, func(s slotStep, at time.Time) int { return s.at.Compare(at) })
	if n == 0 {
		return 0, false
	}
	return steps[n-1].slots, true
}

// quotaSpan is a stretch in which one limit of an account had a known value.
type quotaSpan struct {
	account, window string
	left            int
	from, to        time.Time
	resetsAt        *time.Time
}

// quotaSpans reads when each limit had which value. A reading holds until the
// next one of its window, at most engine.QuotaMaxAge after it was last seen and
// never past its reset. A nil account or window does not narrow.
func (s *Store) quotaSpans(ctx context.Context, from, end time.Time, account, window *string) ([]quotaSpan, error) {
	rows, err := s.q.ListLimitReadings(ctx, sqlcgen.ListLimitReadingsParams{
		RangeEnd: end, ObservedAfter: from.Add(-engine.QuotaMaxAge), Account: account, Window: window,
	})
	if err != nil {
		return nil, fmt.Errorf("list the quota readings: %w", err)
	}
	out := []quotaSpan{}
	for i, r := range rows {
		to := r.LastObservedAt.Add(engine.QuotaMaxAge)
		if i+1 < len(rows) && rows[i+1].Account == r.Account && rows[i+1].Window == r.Window && rows[i+1].FirstObservedAt.Before(to) {
			to = rows[i+1].FirstObservedAt
		}
		if r.ResetsAt != nil && r.ResetsAt.Before(to) {
			to = *r.ResetsAt
		}
		q := quotaSpan{account: r.Account, window: r.Window, left: int(r.LeftPercent), from: r.FirstObservedAt.UTC(), to: to.UTC()}
		if r.ResetsAt != nil {
			reset := r.ResetsAt.UTC()
			q.resetsAt = &reset
		}
		if q.from.Before(from) {
			q.from = from
		}
		if q.to.After(end) {
			q.to = end
		}
		if q.from.Before(q.to) {
			out = append(out, q)
		}
	}
	return out, nil
}

// Resources reports the load of the runners, their slots and the quota of the
// accounts over time.
func (s *Store) Resources(ctx context.Context, span Span, runner *uuid.UUID, account *string, now time.Time) (gen.ResourceActivity, error) {
	size, err := span.size()
	if err != nil {
		return gen.ResourceActivity{}, err
	}
	from, to := span.From.UTC(), span.To.UTC()
	end := to
	if now.Before(end) {
		end = now.UTC()
	}
	recorded, err := s.recordedFrom(ctx, now)
	if err != nil {
		return gen.ResourceActivity{}, err
	}
	out := gen.ResourceActivity{
		From: from, To: to, Bucket: gen.ResourceActivityBucket(span.Bucket), RecordedFrom: recorded,
		Runners: []gen.RunnerLoad{}, Accounts: []gen.AccountQuota{},
	}
	runners, err := s.runners(ctx)
	if err != nil {
		return gen.ResourceActivity{}, err
	}
	samples, err := s.q.AverageRunnerSamples(ctx, sqlcgen.AverageRunnerSamplesParams{
		Bucket:     pgtype.Interval{Microseconds: size.Microseconds(), Valid: true},
		RangeStart: from, RangeEnd: end, RunnerID: runner,
	})
	if err != nil {
		return gen.ResourceActivity{}, fmt.Errorf("average the samples of the runners: %w", err)
	}
	points := map[uuid.UUID]map[time.Time]*gen.RunnerLoadPoint{}
	point := func(id uuid.UUID, start time.Time) *gen.RunnerLoadPoint {
		if points[id] == nil {
			points[id] = map[time.Time]*gen.RunnerLoadPoint{}
		}
		if points[id][start] == nil {
			points[id][start] = &gen.RunnerLoadPoint{Start: start}
		}
		return points[id][start]
	}
	for _, r := range samples {
		p := point(r.RunnerID, r.BucketStart.UTC())
		p.CpuPercent, p.MemoryPercent = known(r.CpuPercent), known(r.MemoryPercent)
	}
	if recorded != nil {
		steps, err := s.slotSteps(ctx, to, runners)
		if err != nil {
			return gen.ResourceActivity{}, err
		}
		for id, own := range steps {
			if runner != nil && *runner != id {
				continue
			}
			for start := from; start.Before(end); start = start.Add(size) {
				at := start.Add(size)
				if end.Before(at) {
					at = end
				}
				if !at.After(*recorded) || (runners[id].deleted != nil && !runners[id].deleted.After(start)) {
					continue
				}
				if n, ok := slotsAt(own, at); ok {
					point(id, start).Slots = &n
				}
			}
		}
	}
	for id, own := range points {
		load := gen.RunnerLoad{RunnerId: id, Name: runners[id].name, Points: []gen.RunnerLoadPoint{}}
		for _, p := range own {
			load.Points = append(load.Points, *p)
		}
		slices.SortFunc(load.Points, func(a, b gen.RunnerLoadPoint) int { return a.Start.Compare(b.Start) })
		out.Runners = append(out.Runners, load)
	}
	slices.SortFunc(out.Runners, func(a, b gen.RunnerLoad) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), slices.Compare(a.RunnerId[:], b.RunnerId[:]))
	})
	spans, err := s.quotaSpans(ctx, from, end, account, nil)
	if err != nil {
		return gen.ResourceActivity{}, err
	}
	out.Accounts = quotaPoints(spans, grid{from: from, end: end, size: size})
	return out, nil
}

// known turns the -1 of a query without a value into none.
func known(v float64) *float64 {
	if v < 0 {
		return nil
	}
	return &v
}

// quotaPoints takes for each account and bucket the least that was left over
// its limits.
func quotaPoints(spans []quotaSpan, g grid) []gen.AccountQuota {
	lowest := map[string]map[int]quotaSpan{}
	for _, q := range spans {
		if lowest[q.account] == nil {
			lowest[q.account] = map[int]quotaSpan{}
		}
		for n := int(q.from.Sub(g.from) / g.size); g.from.Add(time.Duration(n) * g.size).Before(q.to); n++ {
			if have, ok := lowest[q.account][n]; !ok || q.left < have.left {
				lowest[q.account][n] = q
			}
		}
	}
	out := []gen.AccountQuota{}
	for account, own := range lowest {
		a := gen.AccountQuota{Account: account, Points: []gen.AccountQuotaPoint{}}
		for n, q := range own {
			a.Points = append(a.Points, gen.AccountQuotaPoint{Start: g.from.Add(time.Duration(n) * g.size), LeftPercent: q.left, Window: q.window})
		}
		slices.SortFunc(a.Points, func(a, b gen.AccountQuotaPoint) int { return a.Start.Compare(b.Start) })
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b gen.AccountQuota) int { return cmp.Compare(a.Account, b.Account) })
	return out
}
