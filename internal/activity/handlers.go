// SPDX-License-Identifier: Elastic-2.0

package activity

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// defaultBucket is the bucket size when the caller names none.
const defaultBucket = "1h"

// Handlers implements the report operations of the contract and the rounds of
// a task.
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

// GetActivityToday counts the open tasks and the ones closed today.
func (h *Handlers) GetActivityToday(ctx context.Context, req gen.GetActivityTodayRequestObject) (gen.GetActivityTodayResponseObject, error) {
	out, err := h.store.Today(ctx, zoneOf(req.Params.TimeZone), req.Params.Project, h.now())
	if err != nil {
		return nil, asProblem(err)
	}
	return gen.GetActivityToday200JSONResponse(out), nil
}

// GetTaskActivity reports the open tasks and the waiting times over time.
func (h *Handlers) GetTaskActivity(ctx context.Context, req gen.GetTaskActivityRequestObject) (gen.GetTaskActivityResponseObject, error) {
	span := Span{From: req.Params.From, To: req.Params.To, Bucket: defaultBucket}
	if req.Params.Bucket != nil {
		span.Bucket = string(*req.Params.Bucket)
	}
	out, err := h.store.TaskActivity(ctx, span, zoneOf(req.Params.TimeZone), req.Params.Project, h.now())
	if err != nil {
		return nil, asProblem(err)
	}
	return gen.GetTaskActivity200JSONResponse(out), nil
}

// GetResourceActivity reports the load of the hosts, the slots and the quota.
func (h *Handlers) GetResourceActivity(ctx context.Context, req gen.GetResourceActivityRequestObject) (gen.GetResourceActivityResponseObject, error) {
	span := Span{From: req.Params.From, To: req.Params.To, Bucket: defaultBucket}
	if req.Params.Bucket != nil {
		span.Bucket = string(*req.Params.Bucket)
	}
	out, err := h.store.Resources(ctx, span, req.Params.Runner, req.Params.Account, h.now())
	if err != nil {
		return nil, asProblem(err)
	}
	return gen.GetResourceActivity200JSONResponse(out), nil
}

// GetLimitActivity reports what was left of the limits of the accounts.
func (h *Handlers) GetLimitActivity(ctx context.Context, req gen.GetLimitActivityRequestObject) (gen.GetLimitActivityResponseObject, error) {
	out, err := h.store.Limits(ctx, req.Params.From, req.Params.To, req.Params.Account, req.Params.Window, h.now())
	if err != nil {
		return nil, asProblem(err)
	}
	return gen.GetLimitActivity200JSONResponse(out), nil
}

// GetActivityReading says what holds the work up.
func (h *Handlers) GetActivityReading(ctx context.Context, req gen.GetActivityReadingRequestObject) (gen.GetActivityReadingResponseObject, error) {
	out, err := h.store.Reading(ctx, Span{From: req.Params.From, To: req.Params.To}, h.now())
	if err != nil {
		return nil, asProblem(err)
	}
	return gen.GetActivityReading200JSONResponse(out), nil
}

// GetOrchestratorActivity reports what the orchestrator does and costs.
func (h *Handlers) GetOrchestratorActivity(ctx context.Context, req gen.GetOrchestratorActivityRequestObject) (gen.GetOrchestratorActivityResponseObject, error) {
	out, err := h.store.Orchestrator(ctx, req.Params.From, req.Params.To)
	if err != nil {
		return nil, asProblem(err)
	}
	return gen.GetOrchestratorActivity200JSONResponse(out), nil
}

func zoneOf(zone *string) string {
	if zone == nil {
		return "UTC"
	}
	return *zone
}

// GetRunStatistics reports returns, rounds, failures, repeats and findings.
func (h *Handlers) GetRunStatistics(ctx context.Context, req gen.GetRunStatisticsRequestObject) (gen.GetRunStatisticsResponseObject, error) {
	p := req.Params
	q, err := statisticsQueryOf(p.From, p.To, p.GroupBy, Filter{ProjectID: p.Project, Account: p.Account, RunnerID: p.Runner})
	if err != nil {
		return nil, err
	}
	out, err := h.store.Statistics(ctx, q)
	if err != nil {
		return nil, err
	}
	return gen.GetRunStatistics200JSONResponse(out), nil
}

// ListStatisticsTasks lists the tasks behind one number of the statistics.
func (h *Handlers) ListStatisticsTasks(ctx context.Context, req gen.ListStatisticsTasksRequestObject) (gen.ListStatisticsTasksResponseObject, error) {
	p := req.Params
	q, err := statisticsQueryOf(p.From, p.To, p.GroupBy, Filter{ProjectID: p.Project, Account: p.Account, RunnerID: p.Runner})
	if err != nil {
		return nil, err
	}
	if !p.Metric.Valid() {
		return nil, problem.Invalid(problem.Field("metric", gen.InvalidFormat))
	}
	var key, reason, check string
	if p.Key != nil {
		key = *p.Key
	}
	if p.Reason != nil {
		reason = *p.Reason
		if !validReason(p.Metric, reason) {
			return nil, problem.Invalid(problem.Field("reason", gen.InvalidFormat))
		}
	}
	if p.Check != nil {
		check = *p.Check
		if p.Metric != gen.StatisticsMetricCheckFailed && p.Metric != gen.StatisticsMetricCheckRepeated {
			return nil, problem.Invalid(problem.Field("check", gen.InvalidFormat))
		}
	}
	out, err := h.store.StatisticsTasks(ctx, q, p.Metric, key, reason, check)
	if err != nil {
		return nil, err
	}
	return gen.ListStatisticsTasks200JSONResponse(out), nil
}

// GetTaskRounds reports the rounds of a task.
func (h *Handlers) GetTaskRounds(ctx context.Context, req gen.GetTaskRoundsRequestObject) (gen.GetTaskRoundsResponseObject, error) {
	out, ok, err := h.store.Rounds(ctx, req.TaskId)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, problem.ErrNotFound
	}
	return gen.GetTaskRounds200JSONResponse(out), nil
}

// statisticsQueryOf checks what both operations of the statistics take.
func statisticsQueryOf(from, to time.Time, groupBy *gen.StatisticsGroupBy, f Filter) (statisticsQuery, error) {
	q := statisticsQuery{from: from.UTC(), to: to.UTC(), groupBy: gen.StatisticsGroupByStep, filter: f}
	if groupBy != nil {
		q.groupBy = *groupBy
	}
	if !q.groupBy.Valid() {
		return q, problem.Invalid(problem.Field("group_by", gen.InvalidFormat))
	}
	if err := checkRange(q.from, q.to); err != nil {
		return q, asProblem(err)
	}
	return q, nil
}

// validReason reports whether a metric takes the reason.
func validReason(metric gen.StatisticsMetric, reason string) bool {
	switch metric {
	case gen.StatisticsMetricReturned:
		return gen.ReturnReason(reason).Valid()
	case gen.StatisticsMetricFailed:
		return gen.FailureReason(reason).Valid()
	case gen.StatisticsMetricRepeated:
		return reason == repeatAnotherRound || reason == repeatAfterFailure
	case gen.StatisticsMetricRounds:
		return reason == roundsFirstPass
	case gen.StatisticsMetricFinding:
		return slices.Contains([]string{findingOpen, findingDone, findingRejected, string(gen.CancelReasonDuplicate), string(gen.CancelReasonNotWanted), notRecorded}, reason)
	case gen.StatisticsMetricNotFirstPass, gen.StatisticsMetricCheckFailed, gen.StatisticsMetricCheckRepeated:
		return false
	}
	return false
}

// asProblem answers a range the report does not take as the usage series does.
func asProblem(err error) error {
	if errors.Is(err, errTimeZone) {
		return problem.Invalid(problem.FieldWithDetail("time_zone", gen.InvalidFormat, err.Error()))
	}
	if errors.Is(err, errInvalid) {
		return problem.Invalid(problem.FieldWithDetail("from", gen.OutOfRange, err.Error()))
	}
	return err
}
