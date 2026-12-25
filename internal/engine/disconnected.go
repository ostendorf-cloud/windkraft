// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// runnerDisconnectedAfter is how long a runner that takes work is without a
// connection before anybody hears of it. It is longer than the pause after
// which a runner that was refused as disabled asks again, and shorter than
// RunnerGoneAfter.
const runnerDisconnectedAfter = 10 * time.Minute

// checkDisconnected reports each runner that takes work and stays without a
// connection, once, and ends the reports of the runners that are back, paused,
// outside their hours or deleted. Every tick calls it.
func (s *Service) checkDisconnected(ctx context.Context) error {
	if err := s.endDisconnected(ctx); err != nil {
		return err
	}
	// The runners of a process that just started had no time to connect.
	now := s.now()
	if now.Sub(s.startedAt) < runnerDisconnectedAfter {
		return nil
	}
	before := now.Add(-runnerDisconnectedAfter)
	candidates, err := sqlcgen.New(s.pool).ListDisconnectedCandidates(ctx, before)
	if err != nil {
		return fmt.Errorf("list the runners without a connection: %w", err)
	}
	connected := map[uuid.UUID]bool{}
	if s.hub != nil {
		for _, c := range s.hub.Connected() {
			connected[c.ID] = true
		}
	}
	var errs []error
	for _, c := range candidates {
		if connected[c.ID] {
			continue
		}
		if err := s.Do(ctx, func(tx *Tx) error { return tx.reportDisconnected(ctx, c.ID, now, before) }); err != nil {
			errs = append(errs, fmt.Errorf("report the runner %s as not connected: %w", c.ID, err))
		}
	}
	return errors.Join(errs...)
}

// reportDisconnected stores the state of one runner with its notification and
// sends the alarm after the commit.
func (t *Tx) reportDisconnected(ctx context.Context, id uuid.UUID, now, before time.Time) error {
	standing, err := t.standing(ctx)
	if err != nil {
		return err
	}
	runner, err := t.q.SetRunnerDisconnected(ctx, sqlcgen.SetRunnerDisconnectedParams{
		ID: id, ReportedAt: now, Audience: string(standing.audience()), Before: before,
	})
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("mark runner not connected: %w", err)
	}
	if err := t.Notify(ctx, Notification{
		Kind: NotifyRunnerDisconnected, Audience: standing.audience(),
		RunnerID: id, Title: runner.Name, Since: runner.DisconnectedSince,
	}); err != nil {
		return err
	}
	t.Publish(events.Event{Kind: events.KindRunner})
	t.alertDisconnected(id, AlertFiring, SeverityWarning, fmt.Sprintf("Runner %s has not been connected since %s.",
		runner.Name, runner.DisconnectedSince.UTC().Format("2006-01-02 15:04 MST")), now)
	return nil
}

// endDisconnected ends the reports that do not hold any more. Only a runner
// that is back gets a message about it.
func (s *Service) endDisconnected(ctx context.Context) error {
	return s.Do(ctx, func(tx *Tx) error {
		rows, err := tx.q.ClearRunnersDisconnected(ctx)
		if err != nil {
			return fmt.Errorf("end the reports of runners without a connection: %w", err)
		}
		for _, r := range rows {
			tx.Publish(events.Event{Kind: events.KindRunner})
			if r.Back {
				tx.alertDisconnected(r.ID, AlertResolved, SeverityInfo, fmt.Sprintf("Runner %s is connected again.", r.Name), s.now())
			}
		}
		return nil
	})
}

func (t *Tx) alertDisconnected(id uuid.UUID, status, severity, message string, at time.Time) {
	alerter := t.s.alerter
	if alerter == nil {
		return
	}
	a := Alert{
		Event: AlertRunnerDisconnected, Status: status, Severity: severity,
		Message: message, RunnerID: &id, OccurredAt: at,
	}
	t.After(func(ctx context.Context) { alerter.Alert(ctx, a) })
}
