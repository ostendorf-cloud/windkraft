// SPDX-License-Identifier: Elastic-2.0

package incoming

import (
	"context"
	"fmt"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// The reconcile job runs at a fixed interval. A delivery that was lost while
// windkraft was down is found by it.
const (
	ReconcileInterval = 10 * time.Minute
	reconcileOverlap  = 5 * time.Minute
	firstLookback     = 7 * 24 * time.Hour
)

func (s *Service) reconcileLoop(ctx context.Context) {
	t := time.NewTicker(ReconcileInterval)
	defer t.Stop()
	for {
		s.Reconcile(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Reconcile lists the changed issues of every enabled source, feeds them to
// Ingest and reports again every started item whose comment is behind. A
// failure is logged with its source and never stops the others.
func (s *Service) Reconcile(ctx context.Context) {
	q := sqlcgen.New(s.eng.Pool())
	for _, kind := range s.Kinds() {
		sources, err := q.ListEnabledSourcesOfKind(ctx, kind)
		if err != nil {
			s.logger.ErrorContext(ctx, "incoming: list the sources failed", "kind", kind, "error", err)
			continue
		}
		for _, src := range sources {
			if ctx.Err() != nil {
				return
			}
			if err := s.reconcileSource(ctx, q, src); err != nil {
				s.logger.WarnContext(ctx, "incoming: reconcile failed", "kind", kind, "source", src.ID, "error", err)
			}
		}
	}
}

func (s *Service) reconcileSource(ctx context.Context, q *sqlcgen.Queries, src sqlcgen.Source) error {
	adapter := s.adapters[src.Kind]
	started := s.now()
	since := started.Add(-firstLookback)
	if src.ReconciledAt != nil {
		since = src.ReconciledAt.Add(-reconcileOverlap)
	}
	issues, err := adapter.List(ctx, src, since)
	if err != nil {
		s.obs.Delivery(src.Kind, "error")
		return fmt.Errorf("list issues: %w", err)
	}
	if err := s.Ingest(ctx, src.Kind, issues); err != nil {
		return fmt.Errorf("ingest: %w", err)
	}
	if err := q.SetSourceReconciled(ctx, sqlcgen.SetSourceReconciledParams{ID: src.ID, ReconciledAt: &started}); err != nil {
		return fmt.Errorf("remember the time: %w", err)
	}
	items, err := q.ListUnreportedItemsOfSource(ctx, src.ID)
	if err != nil {
		return fmt.Errorf("list items: %w", err)
	}
	for _, item := range items {
		if item.TaskID == nil {
			continue
		}
		task, err := q.GetTask(ctx, *item.TaskID)
		if err != nil {
			continue
		}
		if item.ReportedStatus == nil || *item.ReportedStatus != StatusOf(task) {
			s.enqueue(ctx, item.ID)
		}
	}
	return nil
}
