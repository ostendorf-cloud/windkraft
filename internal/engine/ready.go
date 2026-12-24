// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// setNotReady stores that the host of a runner cannot prepare runs. Only the
// change from ready to not ready tells anybody: later refusals change
// nothing here.
func (s *Service) setNotReady(ctx context.Context, tx *Tx, runnerID uuid.UUID, host HostFailure, reason string) error {
	q := tx.Queries()
	runner, err := q.LockRunnerNotReady(ctx, runnerID)
	if err != nil {
		return fmt.Errorf("lock runner: %w", err)
	}
	if runner.NotReadySince != nil {
		return nil
	}
	now := s.now()
	var url *string
	if host.RepositoryURL != "" {
		url = &host.RepositoryURL
	}
	standing, err := tx.standing(ctx)
	if err != nil {
		return err
	}
	if err := q.SetRunnerNotReady(ctx, sqlcgen.SetRunnerNotReadyParams{
		Audience: string(standing.audience()),
		ID:       runnerID, Cause: string(host.Cause), Reason: reason, Since: now, RepositoryUrl: url, Push: host.Push,
	}); err != nil {
		return fmt.Errorf("mark runner not ready: %w", err)
	}
	if s.notify != nil {
		n := Notification{
			Kind: NotifyRunnerNotReady, Reason: string(host.Cause), Audience: standing.audience(),
			RunnerID: runnerID, Title: runner.Name, OccurredAt: now,
		}
		if err := s.notify.Notify(ctx, q, n); err != nil {
			return fmt.Errorf("notify: %w", err)
		}
		notifier := s.notify
		tx.After(func(context.Context) { notifier.Wake() })
	}
	// The waiting tasks name the runner, so the open pages read them again.
	tx.Publish(events.Event{Kind: events.KindTask})
	if alerter := s.alerter; alerter != nil {
		a := Alert{
			Event: AlertRunnerNotReady, Status: AlertFiring, Severity: SeverityWarning,
			Message:  fmt.Sprintf("Runner %s is not ready: %s", runner.Name, reason),
			RunnerID: &runnerID, Reason: string(host.Cause), OccurredAt: now,
		}
		tx.After(func(ctx context.Context) { alerter.Alert(ctx, a) })
	}
	return nil
}

// RunnerReady ends the state "not ready" of a runner and wakes the scheduler.
// A repeated call changes nothing.
func (r *ReportsHandler) RunnerReady(ctx context.Context, runnerID uuid.UUID) error {
	s := r.s
	return s.Do(ctx, func(tx *Tx) error {
		name, err := tx.Queries().ClearRunnerNotReady(ctx, runnerID)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("mark runner ready: %w", err)
		}
		s.logger.InfoContext(ctx, "runner is ready again", "runner_id", runnerID)
		tx.Publish(events.Event{Kind: events.KindRunner, ID: runnerID})
		// The waiting tasks name the runner, so the open pages read them again.
		tx.Publish(events.Event{Kind: events.KindTask})
		now := s.now()
		tx.After(func(ctx context.Context) {
			if s.alerter != nil {
				s.alerter.Alert(ctx, Alert{
					Event: AlertRunnerNotReady, Status: AlertResolved, Severity: SeverityInfo,
					Message:  fmt.Sprintf("Runner %s is ready again.", name),
					RunnerID: &runnerID, OccurredAt: now,
				})
			}
			s.Wake()
		})
		return nil
	})
}
