// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhours"
)

// hours writes for every runner with hours until when it is outside them. Only what changed is
// written, and only while the stored hours are still those that were read, so a tick never
// overwrites a change by a person.
func (t *tick) hours(ctx context.Context, q *sqlcgen.Queries) error {
	rows, err := q.ListRunnersWithHours(ctx)
	if err != nil {
		return fmt.Errorf("list runners with hours: %w", err)
	}
	var errs []error
	for _, r := range rows {
		hours, err := runnerhours.Parse(r.Hours)
		if err != nil {
			errs = append(errs, fmt.Errorf("runner %s: %w", r.ID, err))
			continue
		}
		var until *time.Time
		if hours != nil {
			until = hours.ClosedUntil(t.now)
		}
		if sameTime(until, r.OutsideHoursUntil) {
			continue
		}
		written, err := q.SetRunnerHours(ctx, sqlcgen.SetRunnerHoursParams{
			ID: r.ID, Hours: r.Hours, ReadHours: r.Hours, OutsideHoursUntil: until, Now: t.now,
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("set the hours of runner %s: %w", r.ID, err))
			continue
		}
		if written > 0 {
			t.s.bus.Publish(events.Event{Kind: events.KindRunner, ID: r.ID})
		}
	}
	return errors.Join(errs...)
}
