// SPDX-License-Identifier: Elastic-2.0

package incoming

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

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

// Reconcile checks the owner of every enabled source, switches off a source
// whose owner lost access, and for the others lists the changed issues, stores
// them for that owner and reports again every started item whose comment is
// behind. A failure is logged with its source and never stops the others.
func (s *Service) Reconcile(ctx context.Context) {
	now := s.now()
	s.accessMu.Lock()
	for key, entry := range s.access {
		if !now.Before(entry.started.Add(ReconcileInterval)) {
			delete(s.access, key)
		}
	}
	s.accessMu.Unlock()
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
	if ok, err := s.checkOwner(ctx, q, src); !ok || err != nil {
		return err
	}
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
	owner := func(Issue) ([]uuid.UUID, error) { return []uuid.UUID{src.OwnerUserID}, nil }
	if err := s.ingest(ctx, src.Kind, issues, src.ID, owner); err != nil {
		return fmt.Errorf("ingest: %w", err)
	}
	if err := s.confirmed(ctx, q, src); err != nil {
		return err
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

// checkOwner reports whether the source may be listed: its owner may sign in
// and may read its place. A definite no switches the source off. A check that
// could not run leaves it on for the next run.
func (s *Service) checkOwner(ctx context.Context, q *sqlcgen.Queries, src sqlcgen.Source) (bool, error) {
	who, err := q.GetSourceReader(ctx, src.OwnerUserID)
	if err != nil {
		return false, fmt.Errorf("load the owner: %w", err)
	}
	reason := "the owner may no longer sign in"
	if s.allowed(who.GithubID, who.GithubLogin) {
		ok, err := s.checkRead(ctx, src.OwnerUserID, src.Kind, src.ExternalKey, Reader{GitHubID: who.GithubID, Login: who.GithubLogin})
		if err != nil {
			return false, fmt.Errorf("check the read access of the owner: %w", err)
		}
		if ok {
			return true, nil
		}
		reason = "the owner has no read access"
	}
	if src.Kind == KindGitHub {
		s.remember(src.OwnerUserID, src.ExternalKey, Reader{}, s.now())
	}
	n, err := q.SwitchSourceOff(ctx, sqlcgen.SwitchSourceOffParams{ID: src.ID, ExternalKey: src.ExternalKey})
	if err != nil {
		return false, fmt.Errorf("switch the source off: %w", err)
	}
	if n > 0 {
		s.logger.WarnContext(ctx, "incoming: source switched off", "kind", src.Kind, "source", src.ID, "reason", reason)
	}
	return false, nil
}
