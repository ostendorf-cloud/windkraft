// SPDX-License-Identifier: Elastic-2.0

package usagereview

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/task"
)

// maxRange is the longest range of a requested review.
const maxRange = 31 * 24 * time.Hour

// Handlers implements the operations of the usage reviews.
type Handlers struct {
	pool   *pgxpool.Pool
	engine *engine.Service
	now    func() time.Time
}

// NewHandlers returns the handlers on a pool and the engine that runs the
// reviews. A nil clock is the system clock.
func NewHandlers(pool *pgxpool.Pool, svc *engine.Service, now func() time.Time) *Handlers {
	if now == nil {
		now = time.Now
	}
	return &Handlers{pool: pool, engine: svc, now: now}
}

// ListUsageReviews returns a page of the reviews, newest first.
func (h *Handlers) ListUsageReviews(ctx context.Context, req gen.ListUsageReviewsRequestObject) (gen.ListUsageReviewsResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	q := sqlcgen.New(h.pool)
	size := page.Size(req.Params.Limit)
	rows, err := q.ListUsageReviews(ctx, sqlcgen.ListUsageReviewsParams{HasCursor: cursor.ID != uuid.Nil, AfterID: cursor.ID, PageSize: page.Fetch(size)})
	if err != nil {
		return nil, fmt.Errorf("list the usage reviews: %w", err)
	}
	rows, next := page.Cut(rows, size, func(r sqlcgen.UsageReview) page.Cursor { return page.Cursor{ID: r.ID} })
	items, err := convert(ctx, q, rows, false)
	if err != nil {
		return nil, err
	}
	return gen.ListUsageReviews200JSONResponse{Items: items, NextCursor: next}, nil
}

// load returns one review with its numbers.
func load(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (gen.UsageReview, error) {
	row, err := q.GetUsageReview(ctx, id)
	if db.IsNoRows(err) {
		return gen.UsageReview{}, problem.ErrNotFound
	}
	if err != nil {
		return gen.UsageReview{}, fmt.Errorf("load the usage review: %w", err)
	}
	items, err := convert(ctx, q, []sqlcgen.UsageReview{row}, true)
	if err != nil {
		return gen.UsageReview{}, err
	}
	return items[0], nil
}

// GetUsageReview returns one review with the numbers its run read.
func (h *Handlers) GetUsageReview(ctx context.Context, req gen.GetUsageReviewRequestObject) (gen.GetUsageReviewResponseObject, error) {
	out, err := load(ctx, sqlcgen.New(h.pool), req.ReviewId)
	if err != nil {
		return nil, err
	}
	return gen.GetUsageReview200JSONResponse(out), nil
}

// RequestUsageReview starts a review of the named range, else of the last 7 days.
func (h *Handlers) RequestUsageReview(ctx context.Context, req gen.RequestUsageReviewRequestObject) (gen.RequestUsageReviewResponseObject, error) {
	user, ok := auth.UserFrom(ctx)
	if !ok || user.ID == uuid.Nil {
		return nil, problem.ErrUnauthenticated
	}
	to := h.now().UTC()
	from := to.Add(-engine.UsageReviewRange)
	var named gen.UsageReviewRequest
	if req.Body != nil {
		named = *req.Body
	}
	switch {
	case named.From == nil && named.To == nil:
	case named.From == nil:
		return nil, problem.Invalid(problem.Field("from", gen.Required))
	case named.To == nil:
		return nil, problem.Invalid(problem.Field("to", gen.Required))
	default:
		from, to = named.From.UTC(), named.To.UTC()
		switch {
		case !from.Before(to):
			return nil, problem.Invalid(problem.FieldWithDetail("to", gen.InvalidFormat, "The end is after the start."))
		case to.Sub(from) > maxRange:
			return nil, problem.Invalid(problem.FieldWithDetail("to", gen.TooLong, "A review covers at most 31 days."))
		}
	}
	var id uuid.UUID
	err := h.engine.Do(ctx, func(tx *engine.Tx) error {
		var err error
		id, err = h.engine.RequestUsageReview(ctx, tx, user.ID, from, to)
		return err
	})
	if err != nil {
		return nil, err
	}
	out, err := load(ctx, sqlcgen.New(h.pool), id)
	if err != nil {
		return nil, err
	}
	out.Numbers = nil
	return gen.RequestUsageReview201JSONResponse(out), nil
}

// CreateUsageReviewTask creates a task from the proposal of a finding, once.
func (h *Handlers) CreateUsageReviewTask(ctx context.Context, req gen.CreateUsageReviewTaskRequestObject) (gen.CreateUsageReviewTaskResponseObject, error) {
	user, ok := auth.UserFrom(ctx)
	if !ok || user.ID == uuid.Nil {
		return nil, problem.ErrUnauthenticated
	}
	var out gen.Task
	err := h.engine.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		// The lock makes two requests for one finding wait for each other.
		finding, err := q.GetUsageReviewFindingForUpdate(ctx, sqlcgen.GetUsageReviewFindingForUpdateParams{
			ReviewID: req.ReviewId, Number: int32(req.Number), //nolint:gosec // The contract bounds it.
		})
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock the finding: %w", err)
		}
		if finding.TaskID != nil {
			return problem.Conflict("A task was made of this finding already")
		}
		review, err := q.GetUsageReview(ctx, req.ReviewId)
		if err != nil {
			return fmt.Errorf("load the usage review: %w", err)
		}
		var numbers gen.UsageReviewNumbers
		if err := json.Unmarshal(review.Numbers, &numbers); err != nil {
			return fmt.Errorf("read the numbers: %w", err)
		}
		title := finding.ProposalTitle
		if req.Body.Title != nil {
			title = *req.Body.Title
		}
		description := describe(finding, numbers, h.engine.ReviewURL(req.ReviewId))
		body := gen.TaskCreate{ProjectId: req.Body.ProjectId, Title: title, Description: &description, Priority: req.Body.Priority}
		if req.Body.State != nil {
			state := gen.TaskCreateState(*req.Body.State)
			body.State = &state
		}
		out, err = task.CreateAndLoad(ctx, tx, engine.Person(&user.ID), body)
		if err != nil {
			return err
		}
		if err := q.SetUsageReviewFindingTask(ctx, sqlcgen.SetUsageReviewFindingTaskParams{ID: finding.ID, TaskID: &out.Id}); err != nil {
			return fmt.Errorf("store the task of the finding: %w", err)
		}
		engine.PublishUsageReview(tx, req.ReviewId)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.CreateUsageReviewTask201JSONResponse(out), nil
}
