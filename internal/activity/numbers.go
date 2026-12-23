// SPDX-License-Identifier: Elastic-2.0

package activity

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// Reading says what holds the work up in the range, over the whole
// installation: slots belong to all projects.
func (s *Store) Reading(ctx context.Context, span Span, now time.Time) (gen.ActivityReading, error) {
	// The reading has no buckets: the bounds are those of the largest one.
	span.Bucket = "1d"
	if _, err := span.size(); err != nil {
		return gen.ActivityReading{}, err
	}
	from, to := span.From.UTC(), span.To.UTC()
	recorded, err := s.recordedFrom(ctx, now)
	if err != nil {
		return gen.ActivityReading{}, err
	}
	out := gen.ActivityReading{From: from, To: to, RecordedFrom: recorded}
	start, end := from, to
	if now.Before(end) {
		end = now.UTC()
	}
	if recorded == nil {
		start = end
	} else if recorded.After(start) {
		start = *recorded
	}
	n := Numbers{Recorded: max(0, end.Sub(start))}
	if n.Recorded >= MinHistory {
		if err := s.numbers(ctx, &n, from, to, start, end, now); err != nil {
			return gen.ActivityReading{}, err
		}
	}
	out.Findings = Read(n)
	return out, nil
}

// numbers fills the numbers of the recorded part, from start to end, of the
// range from from to to.
func (s *Store) numbers(ctx context.Context, n *Numbers, from, to, start, end, now time.Time) error {
	stays, err := s.stays(ctx, from, nil)
	if err != nil {
		return err
	}
	n.Held = map[gen.TaskActivityKind]time.Duration{}
	n.Reasons = map[string]time.Duration{}
	for _, st := range stays {
		if st.state == "backlog" {
			continue
		}
		i, ok := clip(st, start, end)
		if !ok {
			continue
		}
		kind, reason := kindOf(st.state, st.stepStatus, st.audience, st.reason)
		if kind == gen.TaskActivityKindRunning || kind == gen.TaskActivityKindChecking {
			continue
		}
		d := i.to.Sub(i.from)
		n.Held[kind] += d
		n.Reasons[reason] += d
		if st.stepStatus == "waiting" && st.reason == "" {
			n.Unrecorded += d
		}
	}
	waits := func(v []visit) Waits {
		lengths := ended(v, from, to)
		w := Waits{Count: int64(len(lengths))}
		if m := median(lengths); m != nil {
			w.Median = time.Duration(*m * float64(time.Second))
			w.SlowestTenth = time.Duration(*slowestTenth(lengths) * float64(time.Second))
		}
		return w
	}
	n.Runner = waits(runnerWaits(stays, now))
	n.Person = waits(personWaits(stays, gen.TaskActivityKindPerson, now))
	n.Orchestrator = waits(personWaits(stays, gen.TaskActivityKindOrchestrator, now))

	spans, err := s.quotaSpans(ctx, start, end, nil, nil)
	if err != nil {
		return err
	}
	for _, q := range spans {
		if n.Quota == nil || q.left < n.Quota.Left {
			n.Quota = &Quota{Account: q.account, Window: q.window, Left: q.left}
		}
	}
	return s.slotNumbers(ctx, n, start, end)
}

// slotNumbers compares the live runs with the enabled slots over time and reads
// the load of the hosts while every slot was taken.
func (s *Store) slotNumbers(ctx context.Context, n *Numbers, start, end time.Time) error {
	runners, err := s.runners(ctx)
	if err != nil {
		return err
	}
	steps, err := s.slotSteps(ctx, end, runners)
	if err != nil {
		return err
	}
	rows, err := s.q.ListRunsLiveInRange(ctx, sqlcgen.ListRunsLiveInRangeParams{GroupBy: "runner", RangeStart: start, RangeEnd: end})
	if err != nil {
		return fmt.Errorf("list the live runs: %w", err)
	}
	type event struct {
		at   time.Time
		live int
		// runner is set for a change of the slots of a runner.
		runner *uuid.UUID
		slots  int
	}
	events := []event{}
	for _, r := range rows {
		i := stay{from: r.CreatedAt, to: r.EndedAt}
		if c, ok := clip(i, start, end); ok {
			events = append(events, event{at: c.from, live: 1}, event{at: c.to, live: -1})
		}
	}
	slots := map[uuid.UUID]int{}
	for id, own := range steps {
		if v, ok := slotsAt(own, start.Add(time.Microsecond)); ok {
			slots[id] = v
		}
		for _, x := range own {
			if x.at.After(start) && x.at.Before(end) {
				events = append(events, event{at: x.at, runner: &id, slots: x.slots})
			}
		}
	}
	events = append(events, event{at: end})
	slices.SortStableFunc(events, func(a, b event) int { return a.at.Compare(b.at) })

	var fullTime, liveTime, slotTime time.Duration
	var starts, ends []time.Time
	hosts := map[uuid.UUID]bool{}
	live, at := 0, start
	for _, e := range events {
		// A stretch without a change, from at to the event.
		if d := e.at.Sub(at); d > 0 && len(slots) > 0 {
			total := 0
			for _, v := range slots {
				total += v
			}
			liveTime += time.Duration(live) * d
			slotTime += time.Duration(total) * d
			if live >= total {
				fullTime += d
				if len(ends) > 0 && ends[len(ends)-1].Equal(at) {
					ends[len(ends)-1] = e.at
				} else {
					starts, ends = append(starts, at), append(ends, e.at)
				}
				for id := range slots {
					if r := runners[id]; r.deleted == nil || r.deleted.After(at) {
						// With no slot anywhere every host counts, so its load is still read.
						hosts[id] = hosts[id] || slots[id] > 0 || total == 0
					}
				}
			}
		}
		at = e.at
		live += e.live
		if e.runner != nil {
			slots[*e.runner] = e.slots
		}
	}
	n.Full = float64(fullTime) / float64(n.Recorded)
	if slotTime > 0 {
		use := float64(liveTime) / float64(slotTime)
		n.Use = &use
	}
	if len(starts) == 0 {
		return nil
	}
	samples, err := s.q.AverageRunnerSamplesWithin(ctx, sqlcgen.AverageRunnerSamplesWithinParams{Starts: starts, Ends: ends})
	if err != nil {
		return fmt.Errorf("average the load while the slots were full: %w", err)
	}
	loads := map[uuid.UUID]sqlcgen.AverageRunnerSamplesWithinRow{}
	for _, r := range samples {
		loads[r.RunnerID] = r
	}
	for id, has := range hosts {
		if !has {
			continue
		}
		h := Host{ID: id, Name: runners[id].name}
		if l, ok := loads[id]; ok {
			h.CPU, h.Memory = known(l.CpuPercent), known(l.MemoryPercent)
		}
		n.Hosts = append(n.Hosts, h)
	}
	slices.SortFunc(n.Hosts, func(a, b Host) int { return slices.Compare(a.ID[:], b.ID[:]) })
	return nil
}
