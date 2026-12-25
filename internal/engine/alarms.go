// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// Alarm constants.
const (
	// DefaultAlertWaitThreshold is how long a task may wait for a runner
	// before it raises an alarm.
	DefaultAlertWaitThreshold = 15 * time.Minute
	// noRunnerGrace is how long no runner may be connected before the alarm
	// fires, so a restart or a reconnect does not flap.
	noRunnerGrace = 2 * time.Minute
)

// waitKey names one stay of a task in the waiting status.
type waitKey struct {
	task    uuid.UUID
	entered int64 // UnixMicro of step_entered_at
}

// alarmState is what the scheduler remembers about its alarms. It lives in
// memory: after a restart an alarm can fire once more.
type alarmState struct {
	mu sync.Mutex
	// noRunnerSince is when the tick first saw no connected runner. Zero when
	// the condition does not hold.
	noRunnerSince time.Time
	noRunnerFired bool
	// waiting holds the stays already alerted. It is pruned to the tasks that
	// still wait, so it stays bounded.
	waiting map[waitKey]bool
}

// alarms checks the thresholds: no runner connected and a task that waits too
// long for a runner. It runs only while the scheduler is not paused. A planned
// pause of a runner and its hours raise neither: noRunnerAlarm counts only
// runners that take work, and ListLongWaitingTasks leaves out what only the
// others could take and counts the wait from when they take work again.
func (t *tick) alarms(ctx context.Context, q *sqlcgen.Queries) error {
	s := t.s
	if s.alerter == nil {
		return nil
	}
	s.alarms.mu.Lock()
	defer s.alarms.mu.Unlock()
	t.noRunnerAlarm(ctx)

	cutoff := t.now.Add(-s.waitThreshold)
	cursor := sqlcgen.ListLongWaitingTasksParams{EnteredBefore: cutoff, PageSize: batch}
	rows, err := allRows(func() ([]sqlcgen.ListLongWaitingTasksRow, error) { return q.ListLongWaitingTasks(ctx, cursor) },
		func(last sqlcgen.ListLongWaitingTasksRow) {
			cursor.AfterSince, cursor.AfterID = last.WaitingSince, last.ID
		})
	if err != nil {
		return fmt.Errorf("list long waiting tasks: %w", err)
	}
	seen := make(map[waitKey]bool, len(rows))
	for _, r := range rows {
		// The operator heard about the runner already: one message, not one per task.
		held, err := t.heldByNotReady(ctx, q, r.ProjectID, r.RunnerID)
		if err != nil {
			return err
		}
		key := waitKey{task: r.ID, entered: r.WaitingSince.UnixMicro()}
		if held {
			// The stay goes on: a task alerted before does not alert again.
			if s.alarms.waiting[key] {
				seen[key] = true
			}
			continue
		}
		seen[key] = s.alarms.waiting[key]
		if s.alarms.waiting[key] {
			continue
		}
		seen[key] = true
		id, project := r.ID, r.ProjectID
		waited := t.now.Sub(r.WaitingSince).Round(time.Minute)
		s.alerter.Alert(ctx, Alert{
			Event: AlertTaskWaitingTooLong, Status: AlertFiring, Severity: SeverityWarning,
			Message: fmt.Sprintf("Task #%d has waited %s for a runner.", r.Number, waited),
			TaskID:  &id, TaskNumber: r.Number, ProjectID: &project, OccurredAt: t.now,
		})
	}
	s.alarms.waiting = seen
	return nil
}

// heldByNotReady reports whether a task waits only because of runners that are
// not ready: its own runner while it is bound, otherwise every connected runner
// its project allows.
func (t *tick) heldByNotReady(ctx context.Context, q *sqlcgen.Queries, project uuid.UUID, bound *uuid.UUID) (bool, error) {
	if bound != nil {
		r := t.runners[*bound]
		return r != nil && r.takesWork && r.notReady, nil
	}
	cands, err := t.candidates(ctx, q, project, func(r *runnerState) bool { return r.takesWork })
	if err != nil {
		return false, err
	}
	notReady := false
	for _, r := range cands {
		switch {
		case r.notReady:
			notReady = true
		case r.connected:
			return false, nil
		}
	}
	return notReady, nil
}

// noRunnerAlarm fires when at least one runner takes work and none of those
// is connected for the grace time, and resolves when that
// stops.
func (t *tick) noRunnerAlarm(ctx context.Context) {
	s := t.s
	taking, connected := 0, 0
	for _, r := range t.runners {
		if !r.takesWork {
			continue
		}
		taking++
		if r.connected {
			connected++
		}
	}
	a := &s.alarms
	if taking > 0 && connected == 0 {
		if a.noRunnerSince.IsZero() {
			a.noRunnerSince = t.now
		}
		if !a.noRunnerFired && t.now.Sub(a.noRunnerSince) >= noRunnerGrace {
			a.noRunnerFired = true
			s.alerter.Alert(ctx, Alert{
				Event: AlertNoRunnerConnected, Status: AlertFiring, Severity: SeverityCritical,
				Message:    "No runner is connected.",
				OccurredAt: t.now,
			})
		}
		return
	}
	if a.noRunnerFired {
		msg := "A runner is connected again."
		if taking == 0 {
			msg = "No runner takes work now."
		}
		s.alerter.Alert(ctx, Alert{
			Event: AlertNoRunnerConnected, Status: AlertResolved, Severity: SeverityInfo, Message: msg, OccurredAt: t.now,
		})
	}
	a.noRunnerSince, a.noRunnerFired = time.Time{}, false
}

// WaitAlertKeys returns how many stays in waiting the scheduler has alerted
// and still remembers. Tests use it to check that the set stays bounded.
func (s *Service) WaitAlertKeys() []uuid.UUID {
	s.alarms.mu.Lock()
	defer s.alarms.mu.Unlock()
	out := make([]uuid.UUID, 0, len(s.alarms.waiting))
	for k := range s.alarms.waiting {
		out = append(out, k.task)
	}
	return out
}
