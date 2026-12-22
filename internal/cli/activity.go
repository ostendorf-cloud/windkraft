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

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// runRange is one range of the run reports.
type runRange struct {
	name, bucket string
	length, size time.Duration
}

// runRanges are the ranges of the run reports, with the bucket each one is read
// with. The web app uses the same, so both show the same numbers.
var runRanges = []runRange{
	{"24h", "15m", 24 * time.Hour, 15 * time.Minute},
	{"7d", "1h", 7 * 24 * time.Hour, time.Hour},
	{"30d", "6h", 30 * 24 * time.Hour, 6 * time.Hour},
	{"90d", "1d", 90 * 24 * time.Hour, 24 * time.Hour},
}

// DefaultRunRange is the range of a run report when the caller names none.
const DefaultRunRange = "24h"

// RunReport is what a person asks of a run report. Empty fields do not narrow.
type RunReport struct {
	// Range is 24h, 7d, 30d or 90d, empty for DefaultRunRange.
	Range string
	// Project is the name or the ID of a project, Runner of a runner.
	Project, Runner string
	Account         string
}

// ValidRunRange reports whether the reports take the range.
func ValidRunRange(name string) bool {
	return slices.Contains(RunRanges(), name)
}

// RunRanges lists the ranges of the run reports.
func RunRanges() []string {
	out := make([]string, len(runRanges))
	for i, r := range runRanges {
		out[i] = r.name
	}
	return out
}

// query turns a report into the query of the API. The range ends with the
// bucket that runs now.
func (c *Client) runQuery(ctx context.Context, r RunReport, now time.Time) (url.Values, error) {
	name := r.Range
	if name == "" {
		name = DefaultRunRange
	}
	i := slices.IndexFunc(runRanges, func(x runRange) bool { return x.name == name })
	if i < 0 {
		return nil, fmt.Errorf("the range %q is not one of %s", name, strings.Join(RunRanges(), ", "))
	}
	span := runRanges[i]
	to := now.UTC().Truncate(span.size).Add(span.size)
	q := url.Values{
		"from": {to.Add(-span.length).Format(time.RFC3339)}, "to": {to.Format(time.RFC3339)}, "bucket": {span.bucket},
	}
	if strings.TrimSpace(r.Project) != "" {
		p, err := c.FindAnyProject(ctx, r.Project)
		if err != nil {
			return nil, err
		}
		q.Set("project", p.Id.String())
	}
	if strings.TrimSpace(r.Runner) != "" {
		id, err := c.FindRunner(ctx, r.Runner)
		if err != nil {
			return nil, err
		}
		q.Set("runner", id.String())
	}
	if r.Account != "" {
		q.Set("account", r.Account)
	}
	return q, nil
}

// RunActivity reports how many runs were live over time, split by runner,
// account or step. An empty group is runner.
func (c *Client) RunActivity(ctx context.Context, r RunReport, by string, now time.Time) (gen.RunActivity, error) {
	var out gen.RunActivity
	q, err := c.runQuery(ctx, r, now)
	if err != nil {
		return out, err
	}
	if by != "" {
		q.Set("group_by", by)
	}
	err = c.do(ctx, http.MethodGet, "/runs/activity", q, nil, &out)
	return out, err
}

// RunEndings reports how runs ended over time.
func (c *Client) RunEndings(ctx context.Context, r RunReport, now time.Time) (gen.RunEndings, error) {
	var out gen.RunEndings
	q, err := c.runQuery(ctx, r, now)
	if err != nil {
		return out, err
	}
	err = c.do(ctx, http.MethodGet, "/runs/endings", q, nil, &out)
	return out, err
}

// WorkName is the name of a key of the group step: a step has its own name, a
// turn of a chat and the sorting of a message have no step.
func WorkName(key, label string) string {
	switch key {
	case "@chat":
		return "Chat"
	case "@sort":
		return "Sorting"
	}
	return label
}
