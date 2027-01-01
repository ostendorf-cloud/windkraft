// SPDX-License-Identifier: Elastic-2.0

package incoming

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/githubapp"
)

// The statuses a status comment shows.
const (
	StatusStarted     = "started"
	StatusWaiting     = "waiting_for_person"
	StatusPullRequest = "pull_request"
	StatusDone        = "done"
	StatusCanceled    = "canceled"
)

// reportQueueSize bounds the items that wait for the worker.
const reportQueueSize = 256

// reporter holds the queue of the worker that writes to issues.
type reporter struct {
	queue chan uuid.UUID
}

func (r *reporter) init() { r.queue = make(chan uuid.UUID, reportQueueSize) }

// StatusOf derives the status of an item from its task.
func StatusOf(t sqlcgen.Task) string {
	switch {
	case t.State == engine.StateDone:
		return StatusDone
	case t.State == engine.StateCanceled:
		return StatusCanceled
	case t.State == engine.StateNeedsAttention, t.State == engine.StateBacklog, t.StepStatus != nil && *t.StepStatus == "waiting_for_person":
		return StatusWaiting
	case t.PullRequestUrl != nil && *t.PullRequestUrl != "":
		return StatusPullRequest
	}
	return StatusStarted
}

// StatusText is the text of the status comment. It holds the status and links,
// never the content of the task. taskURL may be empty.
func StatusText(status, taskURL string, pullRequestURL *string) string {
	var b strings.Builder
	b.WriteString("**Windkraft**: ")
	switch status {
	case StatusWaiting:
		b.WriteString("waiting for a person.")
	case StatusPullRequest:
		b.WriteString("a pull request is open.")
	case StatusDone:
		b.WriteString("done.")
	case StatusCanceled:
		b.WriteString("canceled.")
	default:
		b.WriteString("started work on this issue.")
	}
	if pullRequestURL != nil && *pullRequestURL != "" && status != StatusWaiting && status != StatusStarted && status != StatusCanceled {
		fmt.Fprintf(&b, "\n\nPull request: %s", *pullRequestURL)
	}
	if taskURL != "" {
		fmt.Fprintf(&b, "\n\nTask: %s", taskURL)
	}
	return b.String()
}

// Run runs the reporter and the reconcile loop until ctx ends.
func (s *Service) Run(ctx context.Context) {
	done := make(chan struct{}, 3)
	go func() { s.watchTasks(ctx); done <- struct{}{} }()
	go func() { s.work(ctx); done <- struct{}{} }()
	go func() { s.reconcileLoop(ctx); done <- struct{}{} }()
	for range 3 {
		<-done
	}
}

// watchTasks queues the item of every task that changed. It never blocks:
// a full queue drops the item, and the reconcile job catches it up.
func (s *Service) watchTasks(ctx context.Context) {
	ch := s.eng.Bus().Subscribe(ctx)
	for e := range ch {
		if e.Kind != events.KindTask || e.TaskID == nil {
			continue
		}
		item, err := sqlcgen.New(s.eng.Pool()).GetIncomingItemOfTask(ctx, e.TaskID)
		if err != nil {
			if !db.IsNoRows(err) && ctx.Err() == nil {
				s.logger.WarnContext(ctx, "incoming: look up the item of a task failed", "error", err)
			}
			continue
		}
		s.enqueue(ctx, item.ID)
	}
}

// enqueue hands an item to the worker without waiting.
func (s *Service) enqueue(ctx context.Context, id uuid.UUID) {
	select {
	case s.reports.queue <- id:
	default:
		s.logger.WarnContext(ctx, "incoming: the report queue is full, the reconcile job catches up", "item", id)
	}
}

func (s *Service) work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-s.reports.queue:
			s.report(ctx, id)
		}
	}
}

// report writes or edits the status comment of one item, with at most three attempts.
func (s *Service) report(ctx context.Context, id uuid.UUID) {
	q := sqlcgen.New(s.eng.Pool())
	item, err := q.LoadIncomingItem(ctx, id)
	if err != nil || item.State != StateStarted || item.TaskID == nil {
		return
	}
	src, err := q.LoadSource(ctx, item.SourceID)
	if err != nil {
		return
	}
	adapter, ok := s.adapters[src.Kind]
	if !ok {
		return
	}
	task, err := q.GetTask(ctx, *item.TaskID)
	if err != nil {
		return
	}
	status := StatusOf(task)
	if item.ReportedStatus != nil && *item.ReportedStatus == status {
		return
	}
	text := StatusText(status, s.eng.TaskURL(task.ID), task.PullRequestUrl)
	var commentID string
	for attempt := 0; ; attempt++ {
		commentID, err = adapter.Report(ctx, src, item, text)
		var limit *githubapp.LimitError
		if errors.Is(err, githubapp.ErrCreateUncertain) || errors.As(err, &limit) {
			break
		}
		if err == nil || ctx.Err() != nil || attempt >= len(s.backoff) {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.backoff[attempt]):
		}
	}
	if err != nil {
		s.obs.Report(src.Kind, "error")
		s.logger.WarnContext(ctx, "incoming: write the status comment failed", "source", src.ID, "item", item.ID, "error", err)
		return
	}
	if err := q.SetIncomingItemReported(ctx, sqlcgen.SetIncomingItemReportedParams{ID: item.ID, StatusCommentID: &commentID, ReportedStatus: &status}); err != nil {
		s.logger.ErrorContext(ctx, "incoming: remember the status comment failed", "item", item.ID, "error", err)
		return
	}
	s.obs.Report(src.Kind, "ok")
}
