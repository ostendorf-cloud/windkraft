// SPDX-License-Identifier: Elastic-2.0

package usagereview

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// convert builds the reviews of the contract from their rows.
func convert(ctx context.Context, q *sqlcgen.Queries, rows []sqlcgen.UsageReview, withNumbers bool) ([]gen.UsageReview, error) {
	out := []gen.UsageReview{}
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, 0, len(rows))
	var users []uuid.UUID
	for _, r := range rows {
		ids = append(ids, r.ID)
		if r.RequestedByUserID != nil {
			users = append(users, *r.RequestedByUserID)
		}
	}
	findings, err := q.ListUsageReviewFindings(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the findings: %w", err)
	}
	usage, err := q.SumUsageOfReviews(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("sum the usage of the reviews: %w", err)
	}
	sessions, err := q.ListSessionsOfReviews(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the sessions of the reviews: %w", err)
	}
	logins, err := q.ListLoginsOfUsers(ctx, users)
	if err != nil {
		return nil, fmt.Errorf("list the logins: %w", err)
	}
	login := map[uuid.UUID]string{}
	for _, l := range logins {
		login[l.ID] = l.GithubLogin
	}
	for _, r := range rows {
		item := gen.UsageReview{
			Id: r.ID, State: gen.UsageReviewState(r.State), From: r.RangeStart.UTC(), To: r.RangeEnd.UTC(),
			ScheduledFor: r.ScheduledFor, Comment: r.Comment, FailureDetail: r.FailureDetail,
			CreatedAt: r.CreatedAt, FinishedAt: r.FinishedAt, Findings: []gen.UsageReviewFinding{},
		}
		if r.RequestedByUserID != nil {
			item.RequestedBy = ptr(login[*r.RequestedByUserID])
		}
		var numbers gen.UsageReviewNumbers
		if r.Numbers != nil {
			if err := json.Unmarshal(r.Numbers, &numbers); err != nil {
				return nil, fmt.Errorf("read the numbers: %w", err)
			}
			if withNumbers {
				item.Numbers = &numbers
			}
		}
		byID := engine.UsageReviewRows(numbers)
		for _, f := range findings {
			if f.ReviewID != r.ID {
				continue
			}
			finding := gen.UsageReviewFinding{
				Number: int(f.Number), Title: f.Title, Cause: f.Cause, Refs: []gen.UsageReviewRow{},
				Proposal: gen.UsageReviewProposal{Kind: gen.UsageReviewProposalKind(f.ProposalKind), Title: f.ProposalTitle, Text: f.ProposalText},
			}
			for _, ref := range f.Refs {
				if row, ok := byID[ref]; ok {
					finding.Refs = append(finding.Refs, row)
				}
			}
			if f.TaskID != nil && f.TaskNumber != nil && f.TaskTitle != nil && f.TaskState != nil {
				finding.Task = &gen.UsageReviewTaskRef{Id: *f.TaskID, Number: *f.TaskNumber, Title: *f.TaskTitle, State: gen.TaskState(*f.TaskState)}
			}
			item.Findings = append(item.Findings, finding)
		}
		for _, u := range usage {
			if u.ReviewID == r.ID {
				item.Usage = gen.UsageReviewUsage{
					Runs: u.Runs, RunsWithoutUsage: u.RunsWithoutUsage, Requests: u.Requests, CostedRequests: u.CostedRequests,
					InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.CacheReadTokens,
					CacheCreationTokens: u.CacheCreationTokens, CostUsd: usd(u.CostMicros),
				}
			}
		}
		for _, s := range sessions {
			if s.ReviewID == r.ID {
				item.SessionId = ptr(s.SessionID)
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// describe writes the description of the task made of a finding: the waste with
// its numbers, the cause, the proposal and the address of the review.
func describe(f sqlcgen.UsageReviewFinding, numbers gen.UsageReviewNumbers, url string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "A usage review of windkraft named this waste for the time from %s to %s.\n\n",
		numbers.From.UTC().Format(time.DateTime+" UTC"), numbers.To.UTC().Format(time.DateTime+" UTC"))
	fmt.Fprintf(&b, "## Waste\n\n%s\n\n", f.Title)
	rows := engine.UsageReviewRows(numbers)
	for _, ref := range f.Refs {
		row, ok := rows[ref]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "- `%s`", strings.ReplaceAll(ref, "`", "'"))
		if row.Name != nil {
			fmt.Fprintf(&b, " (%s)", strings.Join(strings.Fields(*row.Name), " "))
		}
		var parts []string
		add := func(n *int64, unit string) {
			if n != nil {
				parts = append(parts, strconv.FormatInt(*n, 10)+" "+unit)
			}
		}
		add(row.Runs, "runs")
		add(row.TotalTokens, "tokens")
		if row.Share != nil {
			parts = append(parts, fmt.Sprintf("%.1f%% of all tokens", *row.Share*100))
		}
		if row.CostUsd != nil && *row.CostUsd > 0 {
			parts = append(parts, fmt.Sprintf("$%.2f estimated cost", *row.CostUsd))
		}
		add(row.Count, "times")
		if len(parts) > 0 {
			b.WriteString(": " + strings.Join(parts, ", "))
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\n## Cause\n\n%s\n\n## Proposal\n\n%s\n", f.Cause, f.ProposalText)
	if url != "" {
		fmt.Fprintf(&b, "\nReport: %s\n", url)
	}
	return b.String()
}
