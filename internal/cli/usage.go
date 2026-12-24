// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// UsageGroups are the dimensions a usage report splits by.
func UsageGroups() []string {
	return []string{"project", "account", "model", "task", "step", "provider", "agent_type"}
}

// UsageQuery narrows a usage report. An empty field does not narrow.
type UsageQuery struct {
	// From and To are UTC days as YYYY-MM-DD, both inclusive.
	From, To string
	// By is one of UsageGroups.
	By string
	// Project is the ID or the name of a project.
	Project string
	// Account is the name of a provider account.
	Account string
}

// Usage reports the usage of ended runs by day. The server has the defaults and
// checks the range.
func (c *Client) Usage(ctx context.Context, u UsageQuery) (gen.UsageReport, error) {
	var out gen.UsageReport
	if u.By != "" && !slices.Contains(UsageGroups(), u.By) {
		return out, fmt.Errorf("the group %q is not one of %s", u.By, strings.Join(UsageGroups(), ", "))
	}
	for _, day := range []string{u.From, u.To} {
		if _, err := time.Parse(time.DateOnly, day); day != "" && err != nil {
			return out, fmt.Errorf("the day %q is not YYYY-MM-DD", day)
		}
	}
	q := url.Values{}
	for name, value := range map[string]string{"from": u.From, "to": u.To, "group_by": u.By, "account": u.Account} {
		if value != "" {
			q.Set(name, value)
		}
	}
	if u.Project != "" {
		p, err := c.FindAnyProject(ctx, u.Project)
		if err != nil {
			return out, err
		}
		q.Set("project", p.Id.String())
	}
	err := c.do(ctx, http.MethodGet, "/usage", q, nil, &out)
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

// UsageGroupSums are the sums of one group over all days of a report.
type UsageGroupSums struct {
	Key, Label string
	Sums       gen.UsageSums
	// Merged is set only for the group project.
	Merged *int64
}

// UsageByGroup sums the rows of a report with a group over all days. The group
// with the most tokens comes first, because Codex reports no cost.
func UsageByGroup(r gen.UsageReport) []UsageGroupSums {
	groups := map[string]*UsageGroupSums{}
	for _, row := range r.Rows {
		var key, label string
		if row.Key != nil {
			key = *row.Key
		}
		if row.Label != nil {
			label = *row.Label
		}
		g := groups[key]
		if g == nil {
			g = &UsageGroupSums{Key: key, Label: label}
			groups[key] = g
		}
		s := &g.Sums
		s.Runs += row.Runs
		s.RunSeconds += row.RunSeconds
		s.InputTokens += row.InputTokens
		s.OutputTokens += row.OutputTokens
		s.CacheReadTokens += row.CacheReadTokens
		s.CacheCreationTokens += row.CacheCreationTokens
		s.CostUsd += row.CostUsd
		s.Requests += row.Requests
		s.CostedRequests += row.CostedRequests
		if row.MergedPullRequests != nil {
			if g.Merged == nil {
				g.Merged = new(int64)
			}
			*g.Merged += *row.MergedPullRequests
		}
	}
	out := make([]UsageGroupSums, 0, len(groups))
	for _, g := range groups {
		out = append(out, *g)
	}
	tokens := func(s gen.UsageSums) int64 {
		return s.InputTokens + s.OutputTokens + s.CacheReadTokens + s.CacheCreationTokens
	}
	slices.SortFunc(out, func(a, b UsageGroupSums) int {
		return cmp.Or(cmp.Compare(tokens(b.Sums), tokens(a.Sums)), cmp.Compare(a.Key, b.Key))
	})
	return out
}
