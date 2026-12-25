// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// StatisticsGroups are the splits of the statistics.
func StatisticsGroups() []string {
	return []string{"step", "project", "agent_type", "model"}
}

// StatisticsMetrics are the numbers whose tasks can be listed.
func StatisticsMetrics() []string {
	return []string{"returned", "not_first_pass", "rounds", "failed", "repeated", "check_failed", "check_repeated", "finding"}
}

// StatisticsList names one number of the statistics. An empty field does not
// narrow.
type StatisticsList struct {
	Metric, Key, Reason, Check string
}

// ParseCancelReason reads why a task is canceled: duplicate, not-wanted or the
// spelling of the API, not_wanted. An empty text is no reason.
func ParseCancelReason(s string) (*gen.CancelReason, error) {
	if s == "" {
		return nil, nil
	}
	reason := gen.CancelReason(strings.ReplaceAll(word(s), "-", "_"))
	if !reason.Valid() {
		return nil, fmt.Errorf("the reason %q is not duplicate or not-wanted", s)
	}
	return &reason, nil
}

// statisticsQuery is the query of a run report without the buckets the
// statistics do not have.
func (c *Client) statisticsQuery(ctx context.Context, r RunReport, by string, now time.Time) (url.Values, error) {
	if by != "" && !slices.Contains(StatisticsGroups(), by) {
		return nil, fmt.Errorf("the split %q is not one of %s", by, strings.Join(StatisticsGroups(), ", "))
	}
	q, err := c.runQuery(ctx, r, now)
	if err != nil {
		return nil, err
	}
	q.Del("bucket")
	if by != "" {
		q.Set("group_by", by)
	}
	return q, nil
}

// RunStatistics reports returns, rounds, failures, repeats and findings. An
// empty split is step.
func (c *Client) RunStatistics(ctx context.Context, r RunReport, by string, now time.Time) (gen.RunStatistics, error) {
	var out gen.RunStatistics
	q, err := c.statisticsQuery(ctx, r, by, now)
	if err != nil {
		return out, err
	}
	err = c.do(ctx, http.MethodGet, "/runs/statistics", q, nil, &out)
	return out, err
}

// StatisticsTasks lists the tasks behind one number of the statistics.
func (c *Client) StatisticsTasks(ctx context.Context, r RunReport, by string, list StatisticsList, now time.Time) (gen.StatisticsTaskList, error) {
	var out gen.StatisticsTaskList
	if !slices.Contains(StatisticsMetrics(), list.Metric) {
		return out, fmt.Errorf("the metric %q is not one of %s", list.Metric, strings.Join(StatisticsMetrics(), ", "))
	}
	q, err := c.statisticsQuery(ctx, r, by, now)
	if err != nil {
		return out, err
	}
	for name, value := range map[string]string{"metric": list.Metric, "key": list.Key, "reason": list.Reason, "check": list.Check} {
		if value != "" {
			q.Set(name, value)
		}
	}
	err = c.do(ctx, http.MethodGet, "/runs/statistics/tasks", q, nil, &out)
	return out, err
}

// TaskRounds reports the rounds of a task.
func (c *Client) TaskRounds(ctx context.Context, id uuid.UUID) (gen.TaskRounds, error) {
	var out gen.TaskRounds
	err := c.do(ctx, http.MethodGet, "/tasks/"+id.String()+"/rounds", nil, nil, &out)
	return out, err
}
