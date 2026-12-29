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

// UsageGroups are the dimensions a usage report splits by.
func UsageGroups() []string {
	return []string{"project", "account", "model", "task", "step", "provider", "agent_type"}
}

// UsageSessions says whose usage a report counts: the runs, the sessions
// outside windkraft, or both, which is the default of the server.
func UsageSessions() []string { return []string{"all", "runs", "external"} }

func checkUsageSessions(v string) error {
	if v != "" && !slices.Contains(UsageSessions(), v) {
		return fmt.Errorf("the sessions %q are not one of %s", v, strings.Join(UsageSessions(), ", "))
	}
	return nil
}

// UsageQuery narrows a usage report. An empty field does not narrow.
type UsageQuery struct {
	SummaryFilters
	// From and To are UTC days as YYYY-MM-DD, both inclusive.
	From, To string
	// By is one of UsageGroups.
	By string
	// Project is the ID or the name of a project.
	Project string
	// Account is the name of a provider account.
	Account string
	// Sessions is one of UsageSessions: whose usage counts.
	Sessions string
}

// UsageBuckets are the sizes of a bucket of the usage over time.
func UsageBuckets() []string { return []string{"1m", "5m", "15m", "1h", "6h", "1d"} }

// UsageSeriesQuery narrows the usage over time. An empty field does not narrow.
type UsageSeriesQuery struct {
	SummaryFilters
	// From and To are RFC 3339 times. To is exclusive.
	From, To string
	// Bucket is one of UsageBuckets.
	Bucket string
	// By is one of UsageGroups.
	By string
	// Project is the ID or the name of a project.
	Project string
	// Account is the name of a provider account.
	Account string
	// Sessions is one of UsageSessions: whose usage counts.
	Sessions string
}

// UsageSeries reports the usage of ended runs in buckets of time. The API needs
// a range: without To it ends at the next full hour after now, and without From
// it starts 24 hours before To. The server checks the size of the range.
func (c *Client) UsageSeries(ctx context.Context, u UsageSeriesQuery, now time.Time) (gen.UsageSeries, error) {
	var out gen.UsageSeries
	if err := checkUsageGroup(u.By); err != nil {
		return out, err
	}
	if u.Bucket != "" && !slices.Contains(UsageBuckets(), u.Bucket) {
		return out, fmt.Errorf("the bucket %q is not one of %s", u.Bucket, strings.Join(UsageBuckets(), ", "))
	}
	to := now.Truncate(time.Hour).Add(time.Hour)
	var from time.Time
	for _, f := range []struct {
		value string
		into  *time.Time
	}{{u.To, &to}, {u.From, &from}} {
		if f.value == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, f.value)
		if err != nil {
			return out, fmt.Errorf("the time %q is not RFC 3339", f.value)
		}
		*f.into = t
	}
	if u.From == "" {
		from = to.Add(-24 * time.Hour)
	}
	if err := checkUsageSessions(u.Sessions); err != nil {
		return out, err
	}
	q, err := c.usageFilters(ctx, u.By, u.Project, u.Account)
	if err != nil {
		return out, err
	}
	if u.Sessions != "" {
		q.Set("sessions", u.Sessions)
	}
	q.Set("from", from.UTC().Format(time.RFC3339Nano))
	q.Set("to", to.UTC().Format(time.RFC3339Nano))
	if u.Bucket != "" {
		q.Set("bucket", u.Bucket)
	}
	err = c.do(ctx, http.MethodGet, "/usage/series", q, nil, &out)
	return out, err
}

// RowSums are the numbers of a row of a report.
func RowSums(r gen.UsageReportRow) gen.UsageSums {
	return gen.UsageSums{
		Runs: r.Runs, RunSeconds: r.RunSeconds, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
		CacheReadTokens: r.CacheReadTokens, CacheCreationTokens: r.CacheCreationTokens, CostUsd: r.CostUsd,
		Requests: r.Requests, CostedRequests: r.CostedRequests, EstimatedRequests: r.EstimatedRequests,
		CacheShare: r.CacheShare, SplitRequests: r.SplitRequests, CostByKind: r.CostByKind, CacheSavedUsd: r.CacheSavedUsd,
	}
}

// PointSums are the numbers of a point of the usage over time.
func PointSums(p gen.UsageSeriesPoint) gen.UsageSums {
	return gen.UsageSums{
		Runs: p.Runs, RunSeconds: p.RunSeconds, InputTokens: p.InputTokens, OutputTokens: p.OutputTokens,
		CacheReadTokens: p.CacheReadTokens, CacheCreationTokens: p.CacheCreationTokens, CostUsd: p.CostUsd,
		Requests: p.Requests, CostedRequests: p.CostedRequests, EstimatedRequests: p.EstimatedRequests,
		CacheShare: p.CacheShare, SplitRequests: p.SplitRequests, CostByKind: p.CostByKind, CacheSavedUsd: p.CacheSavedUsd,
	}
}

// GroupSums are the numbers of a group of a report.
func GroupSums(g gen.UsageGroup) gen.UsageSums {
	return gen.UsageSums{
		Runs: g.Runs, RunSeconds: g.RunSeconds, InputTokens: g.InputTokens, OutputTokens: g.OutputTokens,
		CacheReadTokens: g.CacheReadTokens, CacheCreationTokens: g.CacheCreationTokens, CostUsd: g.CostUsd,
		Requests: g.Requests, CostedRequests: g.CostedRequests, EstimatedRequests: g.EstimatedRequests,
		CacheShare: g.CacheShare, SplitRequests: g.SplitRequests, CostByKind: g.CostByKind, CacheSavedUsd: g.CacheSavedUsd,
	}
}

// TaskUsage reports the usage of the ended runs of a task by step.
func (c *Client) TaskUsage(ctx context.Context, id uuid.UUID) (gen.TaskUsage, error) {
	var out gen.TaskUsage
	err := c.do(ctx, http.MethodGet, "/tasks/"+id.String()+"/usage", nil, nil, &out)
	return out, err
}

func checkUsageGroup(by string) error {
	if by != "" && !slices.Contains(UsageGroups(), by) {
		return fmt.Errorf("the group %q is not one of %s", by, strings.Join(UsageGroups(), ", "))
	}
	return nil
}

// usageFilters are the parameters both usage reports share.
func (c *Client) usageFilters(ctx context.Context, by, project, account string) (url.Values, error) {
	q := url.Values{}
	if by != "" {
		q.Set("group_by", by)
	}
	if account != "" {
		q.Set("account", account)
	}
	if project != "" {
		p, err := c.FindAnyProject(ctx, project)
		if err != nil {
			return nil, err
		}
		q.Set("project", p.Id.String())
	}
	return q, nil
}

// Usage reports the usage of ended runs by day. The server has the defaults and
// checks the range.
func (c *Client) Usage(ctx context.Context, u UsageQuery) (gen.UsageReport, error) {
	var out gen.UsageReport
	if err := checkUsageGroup(u.By); err != nil {
		return out, err
	}
	for _, day := range []string{u.From, u.To} {
		if _, err := time.Parse(time.DateOnly, day); day != "" && err != nil {
			return out, fmt.Errorf("the day %q is not YYYY-MM-DD", day)
		}
	}
	if err := checkUsageSessions(u.Sessions); err != nil {
		return out, err
	}
	q, err := c.usageFilters(ctx, u.By, u.Project, u.Account)
	if err != nil {
		return out, err
	}
	if u.Sessions != "" {
		q.Set("sessions", u.Sessions)
	}
	for name, value := range map[string]string{"from": u.From, "to": u.To} {
		if value != "" {
			q.Set(name, value)
		}
	}
	err = c.do(ctx, http.MethodGet, "/usage", q, nil, &out)
	return out, err
}

// Budgets lists the budgets of the accounts with what they spent today and this
// month.
func (c *Client) Budgets(ctx context.Context) ([]gen.Budget, error) {
	out := []gen.Budget{}
	err := c.do(ctx, http.MethodGet, "/budgets", nil, nil, &out)
	return out, err
}

// Scheduler reads the state of the scheduler.
func (c *Client) Scheduler(ctx context.Context) (gen.Scheduler, error) {
	var out gen.Scheduler
	err := c.do(ctx, http.MethodGet, "/scheduler", nil, nil, &out)
	return out, err
}

// SummaryFilters narrow only attribution, reading and notices.
type SummaryFilters struct{ Step, Provider, Workflow string }

// UsageSummary reads completion costs and run observations for the same range as a report.
func (c *Client) UsageSummary(ctx context.Context, from, to time.Time, project, account, sessions string, filters SummaryFilters) (*gen.UsageSummary, error) {
	if sessions == "external" {
		return nil, nil
	}
	q, err := c.usageFilters(ctx, "", project, account)
	if err != nil {
		return nil, err
	}
	q.Set("from", from.UTC().Format(time.RFC3339Nano))
	q.Set("to", to.UTC().Format(time.RFC3339Nano))
	for k, v := range map[string]string{"step": filters.Step, "provider": filters.Provider, "workflow": filters.Workflow} {
		if v != "" {
			q.Set(k, v)
		}
	}
	var out *gen.UsageSummary
	err = c.do(ctx, http.MethodGet, "/usage/summary", q, nil, &out)
	return out, err
}
