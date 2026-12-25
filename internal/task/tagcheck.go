// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// maxTagCheckTasks is the most tasks each list of a tag check holds.
const maxTagCheckTasks = 50

// SetTagCheck turns the comparison of releases with the Git tags on: wake
// starts the check that was asked for. Without it the server has no GitHub App.
// Call it before the first request.
func (h *Handlers) SetTagCheck(wake func()) { h.wakeTagCheck = wake }

// CheckRelease asks for the comparison of a published version with the tags.
func (h *Handlers) CheckRelease(ctx context.Context, req gen.CheckReleaseRequestObject) (gen.CheckReleaseResponseObject, error) {
	var out gen.ReleaseDetail
	asked := false
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		pid := req.ProjectId
		if err := projectMustExist(ctx, q, pid); err != nil {
			return err
		}
		if h.wakeTagCheck == nil {
			return problem.InvalidState("The server has no GitHub App to read the tags with")
		}
		if _, err := q.GetReleaseTagCheck(ctx, sqlcgen.GetReleaseTagCheckParams{ProjectID: pid, Version: req.Release}); db.IsNoRows(err) {
			return problem.InvalidState("The version is not published")
		} else if err != nil {
			return fmt.Errorf("get the release: %w", err)
		}
		rows, err := q.RequestTagCheck(ctx, sqlcgen.RequestTagCheckParams{ProjectID: pid, Version: req.Release})
		if err != nil {
			return fmt.Errorf("ask for the check: %w", err)
		}
		if asked = rows > 0; asked {
			tx.Publish(events.Event{Kind: events.KindProject, ID: pid, ProjectID: &pid})
		}
		out, err = h.releaseDetail(ctx, q, pid, req.Release)
		return err
	})
	if err != nil {
		return nil, err
	}
	if asked {
		h.wakeTagCheck()
	}
	return gen.CheckRelease200JSONResponse(out), nil
}

// tagCheck returns the state and, of a finished check, the result of a release.
// The difference is computed here from the stored tag and the current
// released_in, so it cannot go stale.
func (h *Handlers) tagCheck(ctx context.Context, q *sqlcgen.Queries, project uuid.UUID, version string) (gen.ReleaseTagCheck, error) {
	out := gen.ReleaseTagCheck{
		Available: h.wakeTagCheck != nil, State: gen.ReleaseTagCheckStateNone,
		Differences: []gen.ReleaseTagDifference{}, NotChecked: []gen.ReleaseTagSkipped{},
	}
	check, err := q.GetReleaseTagCheck(ctx, sqlcgen.GetReleaseTagCheckParams{ProjectID: project, Version: version})
	if db.IsNoRows(err) {
		return out, nil // Not published.
	}
	if err != nil {
		return out, fmt.Errorf("get the tag check: %w", err)
	}
	out.State, out.CheckedAt = gen.ReleaseTagCheckState(check.TagCheckState), check.TagCheckedAt
	if check.TagCheckReason != "" {
		reason := gen.ReleaseTagCheckFailure(check.TagCheckReason)
		out.Reason = &reason
	}
	if out.State != gen.ReleaseTagCheckStateDone {
		return out, nil
	}
	rows, err := q.ListTagCheckResults(ctx, sqlcgen.ListTagCheckResultsParams{ProjectID: project, Version: version})
	if err != nil {
		return out, fmt.Errorf("list the results of the tag check: %w", err)
	}
	for _, r := range rows {
		switch {
		case r.Reason != "":
			out.Counts.NotChecked++
			if len(out.NotChecked) < maxTagCheckTasks {
				out.NotChecked = append(out.NotChecked, gen.ReleaseTagSkipped{
					TaskId: r.ID, Number: r.Number, Title: r.Title, Reason: gen.ReleaseTagSkipReason(r.Reason),
				})
			}
		case differs(version, r.ReleasedIn, r.TagVersion):
			out.Counts.Different++
			if len(out.Differences) < maxTagCheckTasks {
				out.Differences = append(out.Differences, gen.ReleaseTagDifference{
					TaskId: r.ID, Number: r.Number, Title: r.Title, ReleasedIn: r.ReleasedIn, TagVersion: r.TagVersion,
				})
			}
		default:
			out.Counts.Matching++
		}
	}
	return out, nil
}

// differs reports whether the tag of a checked task of a version contradicts
// the assignment. A task released in the version differs when its tag is
// another or none, one that is released in none when its tag is the version or
// lower.
func differs(version string, releasedIn, tag *string) bool {
	if releasedIn != nil {
		return tag == nil || *tag != version
	}
	// compareReleases puts the higher version first.
	return tag != nil && compareReleases(*tag, version) >= 0
}
