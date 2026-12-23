// SPDX-License-Identifier: Elastic-2.0

package activity

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// errTimeZone says the time zone of a report is not one the database knows.
var errTimeZone = errors.New("the time zone is not known")

// stay is a stretch a task spent in one state for one reason.
type stay struct {
	task                                uuid.UUID
	state, stepStatus, audience, reason string
	from                                time.Time
	// to is nil while the stay is open.
	to *time.Time
}

// recordedFrom is the start of the history: the oldest recorded stay, or the
// start of what the retention keeps when that is later. It is nil while nothing
// is recorded.
func (s *Store) recordedFrom(ctx context.Context, now time.Time) (*time.Time, error) {
	oldest, err := s.q.OldestStay(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the start of the history: %w", err)
	}
	if s.retention > 0 {
		if kept := now.Add(-s.retention); kept.After(oldest) {
			oldest = kept
		}
	}
	oldest = oldest.UTC()
	return &oldest, nil
}

// stays reads the stays of the tasks that have one that is open or ended after
// since, in the order of the task and then of time.
func (s *Store) stays(ctx context.Context, since time.Time, project *uuid.UUID) ([]stay, error) {
	rows, err := s.q.ListStaysSince(ctx, sqlcgen.ListStaysSinceParams{RangeStart: since, ProjectID: project})
	if err != nil {
		return nil, fmt.Errorf("list the stays of tasks: %w", err)
	}
	out := make([]stay, 0, len(rows))
	for _, r := range rows {
		out = append(out, stay{
			task: r.TaskID, state: r.State, stepStatus: r.StepStatus, audience: r.Audience, reason: r.Reason,
			from: r.StartedAt, to: r.EndedAt,
		})
	}
	return out, nil
}

// clip cuts a stay to a stretch of time. An open stay lasts until its end.
func clip(s stay, from, end time.Time) (interval, bool) {
	i := interval{from: s.from.UTC(), to: end}
	if s.to != nil && s.to.Before(end) {
		i.to = s.to.UTC()
	}
	if i.from.Before(from) {
		i.from = from
	}
	return i, i.from.Before(i.to)
}

// TaskActivity reports the open tasks over time by kind and reason, the waits,
// the time from start to done and the tasks of each day.
func (s *Store) TaskActivity(ctx context.Context, span Span, zone string, project *uuid.UUID, now time.Time) (gen.TaskActivity, error) {
	size, err := span.size()
	if err != nil {
		return gen.TaskActivity{}, err
	}
	if err := s.knownZone(ctx, zone); err != nil {
		return gen.TaskActivity{}, err
	}
	from, to := span.From.UTC(), span.To.UTC()
	recorded, err := s.recordedFrom(ctx, now)
	if err != nil {
		return gen.TaskActivity{}, err
	}
	stays, err := s.stays(ctx, from, project)
	if err != nil {
		return gen.TaskActivity{}, err
	}
	out := gen.TaskActivity{
		From: from, To: to, Bucket: gen.TaskActivityBucket(span.Bucket), TimeZone: zone, RecordedFrom: recorded,
		Points: []gen.TaskActivityPoint{}, Days: []gen.ActivityDay{},
	}
	end := to
	if now.Before(end) {
		end = now.UTC()
	}
	if recorded != nil {
		out.Points = taskPoints(stays, grid{from: from, end: end, size: size}, *recorded)
	}
	out.Waits.Runner = waitStats(runnerWaits(stays, now), from, to)
	out.Waits.Person = waitStats(personWaits(stays, gen.TaskActivityKindPerson, now), from, to)
	out.Waits.Orchestrator = waitStats(personWaits(stays, gen.TaskActivityKindOrchestrator, now), from, to)

	done, err := s.q.ListStartToDone(ctx, sqlcgen.ListStartToDoneParams{RangeStart: from, RangeEnd: to, ProjectID: project})
	if err != nil {
		return gen.TaskActivity{}, fmt.Errorf("list the done tasks: %w", err)
	}
	durations := make([]time.Duration, 0, len(done))
	for _, r := range done {
		durations = append(durations, max(0, r.DoneAt.Sub(r.StartedAt)))
	}
	slices.Sort(durations)
	out.StartToDone = gen.ActivityDurations{Count: int64(len(durations)), MedianSeconds: median(durations), SlowestTenthSeconds: slowestTenth(durations)}

	first, err := s.dayOf(ctx, from, zone)
	if err != nil {
		return gen.TaskActivity{}, err
	}
	last, err := s.dayOf(ctx, to.Add(-time.Microsecond), zone)
	if err != nil {
		return gen.TaskActivity{}, err
	}
	days, err := s.q.CountTasksByDay(ctx, sqlcgen.CountTasksByDayParams{FirstDay: first.Day, LastDay: last.Day, TimeZone: zone, ProjectID: project})
	if err != nil {
		return gen.TaskActivity{}, fmt.Errorf("count the tasks of each day: %w", err)
	}
	for _, d := range days {
		out.Days = append(out.Days, gen.ActivityDay{Date: date(d.Day), Opened: d.Opened, Done: d.Done, Canceled: d.Canceled})
	}
	return out, nil
}

// Today counts the open tasks as they are now and the ones closed today.
func (s *Store) Today(ctx context.Context, zone string, project *uuid.UUID, now time.Time) (gen.ActivityToday, error) {
	if err := s.knownZone(ctx, zone); err != nil {
		return gen.ActivityToday{}, err
	}
	day, err := s.dayOf(ctx, now, zone)
	if err != nil {
		return gen.ActivityToday{}, err
	}
	out := gen.ActivityToday{Date: date(day.Day), TimeZone: zone}
	rows, err := s.q.CountOpenTasks(ctx, project)
	if err != nil {
		return gen.ActivityToday{}, fmt.Errorf("count the open tasks: %w", err)
	}
	for _, r := range rows {
		if r.State == "backlog" {
			out.Backlog += r.Tasks
			continue
		}
		out.Open += r.Tasks
		kind, _ := kindOf(r.State, r.StepStatus, r.Audience, r.Reason)
		w := &out.Waiting
		var count *int64
		switch kind {
		case gen.TaskActivityKindRunning, gen.TaskActivityKindChecking:
			out.Running += r.Tasks
			continue
		case gen.TaskActivityKindRunner:
			count = &w.Runner
		case gen.TaskActivityKindLimit:
			count = &w.Limit
		case gen.TaskActivityKindDependency:
			count = &w.Dependency
		case gen.TaskActivityKindPerson:
			count = &w.Person
		case gen.TaskActivityKindOrchestrator:
			count = &w.Orchestrator
		case gen.TaskActivityKindOther:
			count = &w.Other
		}
		*count += r.Tasks
		w.Total += r.Tasks
	}
	closed, err := s.q.CountTasksByDay(ctx, sqlcgen.CountTasksByDayParams{FirstDay: day.Day, LastDay: day.Day, TimeZone: zone, ProjectID: project})
	if err != nil {
		return gen.ActivityToday{}, fmt.Errorf("count the tasks closed today: %w", err)
	}
	for _, d := range closed {
		out.Closed = gen.ActivityClosedCounts{Done: d.Done, Canceled: d.Canceled}
	}
	return out, nil
}

func (s *Store) knownZone(ctx context.Context, zone string) error {
	ok, err := s.q.TimeZoneExists(ctx, zone)
	if err != nil {
		return fmt.Errorf("look up the time zone: %w", err)
	}
	if !ok {
		return fmt.Errorf("%w: %q", errTimeZone, zone)
	}
	return nil
}

func (s *Store) dayOf(ctx context.Context, at time.Time, zone string) (sqlcgen.DayOfRow, error) {
	day, err := s.q.DayOf(ctx, sqlcgen.DayOfParams{Moment: at, TimeZone: zone})
	if err != nil {
		return sqlcgen.DayOfRow{}, fmt.Errorf("find the day: %w", err)
	}
	return day, nil
}

func date(d pgtype.Date) openapi_types.Date { return openapi_types.Date{Time: d.Time} }

// taskPoints averages the number of tasks of each kind and reason over the
// recorded part of each bucket.
func taskPoints(stays []stay, g grid, recorded time.Time) []gen.TaskActivityPoint {
	type key struct {
		kind   gen.TaskActivityKind
		reason string
	}
	start := g.from
	if recorded.After(start) {
		start = recorded
	}
	byKey := map[key][]interval{}
	for _, s := range stays {
		if s.state == "backlog" {
			continue
		}
		if i, ok := clip(s, start, g.end); ok {
			kind, reason := kindOf(s.state, s.stepStatus, s.audience, s.reason)
			byKey[key{kind, reason}] = append(byKey[key{kind, reason}], i)
		}
	}
	points := []gen.TaskActivityPoint{}
	for k, intervals := range byKey {
		for n, b := range sweep(intervals, g) {
			at := g.from.Add(time.Duration(n) * g.size)
			lo, hi := at, at.Add(g.size)
			if start.After(lo) {
				lo = start
			}
			if g.end.Before(hi) {
				hi = g.end
			}
			points = append(points, gen.TaskActivityPoint{
				Start: at, Kind: k.kind, Reason: k.reason, Average: b.live.Seconds() / hi.Sub(lo).Seconds(),
			})
		}
	}
	slices.SortFunc(points, func(a, b gen.TaskActivityPoint) int {
		return cmp.Or(a.Start.Compare(b.Start), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Reason, b.Reason))
	})
	return points
}

// visit is one unbroken wait of a task.
type visit struct {
	// length is the time that counts for the wait.
	length time.Duration
	// ended is nil while the wait is open.
	ended *time.Time
	// counting is false for an open wait for a runner that another reason holds
	// now: it is not a wait for a runner at this moment.
	counting bool
}

// visits joins the stays of each task that follow each other without a gap and
// that in accepts. counts says which of them add to the length.
func visits(stays []stay, now time.Time, in, counts func(stay) bool) []visit {
	var out []visit
	var open *visit
	var last stay
	flush := func() {
		if open != nil {
			out = append(out, *open)
			open = nil
		}
	}
	for _, s := range stays {
		if !in(s) {
			if s.task == last.task {
				flush()
			}
			continue
		}
		if open == nil || s.task != last.task || last.to == nil || s.from.After(*last.to) {
			flush()
			open = &visit{}
		}
		to := now
		if s.to != nil {
			to = *s.to
		}
		open.counting = counts(s)
		if open.counting {
			open.length += max(0, to.Sub(s.from))
		}
		open.ended = s.to
		last = s
	}
	flush()
	return out
}

// runnerWaits are the visits to the waiting state. Their length leaves out the
// time with another recorded reason than a runner. Time without one counts.
func runnerWaits(stays []stay, now time.Time) []visit {
	return visits(stays, now,
		func(s stay) bool { return s.state == "active" && s.stepStatus == "waiting" },
		func(s stay) bool { return s.reason == "" || waitingKinds[s.reason] == gen.TaskActivityKindRunner })
}

// personWaits are the visits to the kind of a person or of the orchestrator.
func personWaits(stays []stay, person gen.TaskActivityKind, now time.Time) []visit {
	return visits(stays, now,
		func(s stay) bool {
			if s.state == "backlog" {
				return false
			}
			kind, _ := kindOf(s.state, s.stepStatus, s.audience, s.reason)
			return kind == person
		},
		func(stay) bool { return true })
}

// ended are the lengths of the waits that ended in the range, sorted.
func ended(waits []visit, from, to time.Time) []time.Duration {
	out := []time.Duration{}
	for _, v := range waits {
		if v.ended != nil && !v.ended.Before(from) && v.ended.Before(to) {
			out = append(out, v.length)
		}
	}
	slices.Sort(out)
	return out
}

func waitStats(waits []visit, from, to time.Time) gen.ActivityWaits {
	lengths := ended(waits, from, to)
	out := gen.ActivityWaits{Count: int64(len(lengths)), MedianSeconds: median(lengths), SlowestTenthSeconds: slowestTenth(lengths)}
	var oldest time.Duration
	for _, v := range waits {
		if v.ended == nil && v.counting {
			out.Open++
			oldest = max(oldest, v.length)
		}
	}
	if out.Open > 0 {
		seconds := oldest.Seconds()
		out.OldestOpenSeconds = &seconds
	}
	return out
}

// median of sorted durations in seconds, nil for none.
func median(sorted []time.Duration) *float64 {
	n := len(sorted)
	if n == 0 {
		return nil
	}
	v := (sorted[(n-1)/2] + sorted[n/2]).Seconds() / 2
	return &v
}

// slowestTenth is the 90th percentile by nearest rank of sorted durations, nil
// for none.
func slowestTenth(sorted []time.Duration) *float64 {
	n := len(sorted)
	if n == 0 {
		return nil
	}
	v := sorted[(9*n+9)/10-1].Seconds()
	return &v
}
