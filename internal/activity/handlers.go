// SPDX-License-Identifier: Elastic-2.0

package activity

import (
	"context"
	"errors"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// defaultBucket is the bucket size when the caller names none.
const defaultBucket = "1h"

// Handlers implements the run report operations of the contract.
type Handlers struct {
	store *Store
	now   func() time.Time
}

// NewHandlers returns the handlers on a store. A nil clock is the system clock.
func NewHandlers(store *Store, now func() time.Time) *Handlers {
	if now == nil {
		now = time.Now
	}
	return &Handlers{store: store, now: now}
}

// GetRunActivity reports how many runs were live over time.
func (h *Handlers) GetRunActivity(ctx context.Context, req gen.GetRunActivityRequestObject) (gen.GetRunActivityResponseObject, error) {
	span := Span{From: req.Params.From, To: req.Params.To, Bucket: defaultBucket}
	if req.Params.Bucket != nil {
		span.Bucket = string(*req.Params.Bucket)
	}
	group := gen.RunGroupByRunner
	if req.Params.GroupBy != nil {
		group = *req.Params.GroupBy
	}
	out, err := h.store.Activity(ctx, span, group, Filter{ProjectID: req.Params.Project, Account: req.Params.Account, RunnerID: req.Params.Runner}, h.now())
	if err != nil {
		return nil, asProblem(err)
	}
	return gen.GetRunActivity200JSONResponse(out), nil
}

// GetRunEndings reports how runs ended over time.
func (h *Handlers) GetRunEndings(ctx context.Context, req gen.GetRunEndingsRequestObject) (gen.GetRunEndingsResponseObject, error) {
	span := Span{From: req.Params.From, To: req.Params.To, Bucket: defaultBucket}
	if req.Params.Bucket != nil {
		span.Bucket = string(*req.Params.Bucket)
	}
	out, err := h.store.Endings(ctx, span, Filter{ProjectID: req.Params.Project, Account: req.Params.Account, RunnerID: req.Params.Runner})
	if err != nil {
		return nil, asProblem(err)
	}
	return gen.GetRunEndings200JSONResponse(out), nil
}

// asProblem answers a range the report does not take as the usage series does.
func asProblem(err error) error {
	if errors.Is(err, errInvalid) {
		return problem.Invalid(problem.FieldWithDetail("from", gen.OutOfRange, err.Error()))
	}
	return err
}
