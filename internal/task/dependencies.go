// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// dependencyOf converts a row of a link to its form in the API.
func dependencyOf(id uuid.UUID, number int64, project uuid.UUID, title, state string, pr *string, createdBy string, waived bool) gen.TaskDependency {
	return gen.TaskDependency{
		Id: id, Number: int(number), ProjectId: project, Title: title, State: gen.TaskState(state),
		PullRequestUrl: pr, CreatedBy: gen.TaskCreator(createdBy), Waived: waived,
	}
}

// attachDependencies fills blocked_by of the summaries with one query.
func attachDependencies(ctx context.Context, q *sqlcgen.Queries, summaries ...*gen.TaskSummary) error {
	if len(summaries) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(summaries))
	for _, s := range summaries {
		ids = append(ids, s.Id)
		s.BlockedBy = []gen.TaskDependency{}
	}
	rows, err := q.ListDependenciesOfTasks(ctx, ids)
	if err != nil {
		return fmt.Errorf("list dependencies: %w", err)
	}
	byTask := map[uuid.UUID][]gen.TaskDependency{}
	for _, r := range rows {
		byTask[r.TaskID] = append(byTask[r.TaskID], dependencyOf(r.ID, r.Number, r.ProjectID, r.Title, r.State, r.PullRequestUrl, r.CreatedBy, r.Waived))
	}
	for _, s := range summaries {
		if d := byTask[s.Id]; d != nil {
			s.BlockedBy = d
		}
	}
	return nil
}

// refs returns a pointer to each summary of the lists.
func refs(lists ...[]gen.TaskSummary) []*gen.TaskSummary {
	var out []*gen.TaskSummary
	for _, l := range lists {
		for i := range l {
			out = append(out, &l[i])
		}
	}
	return out
}

// fillDependencies fills the links of a task in the full form, in both
// directions, and the open chain behind it.
func fillDependencies(ctx context.Context, q *sqlcgen.Queries, out *gen.Task) error {
	out.BlockedBy, out.Blocking, out.BlockedByIndirect = []gen.TaskDependency{}, []gen.TaskDependency{}, []gen.TaskDependency{}
	before, err := q.ListDependenciesOfTasks(ctx, []uuid.UUID{out.Id})
	if err != nil {
		return fmt.Errorf("list dependencies: %w", err)
	}
	for _, r := range before {
		out.BlockedBy = append(out.BlockedBy, dependencyOf(r.ID, r.Number, r.ProjectID, r.Title, r.State, r.PullRequestUrl, r.CreatedBy, r.Waived))
	}
	after, err := q.ListDependentsOfTasks(ctx, []uuid.UUID{out.Id})
	if err != nil {
		return fmt.Errorf("list dependents: %w", err)
	}
	for _, r := range after {
		out.Blocking = append(out.Blocking, dependencyOf(r.ID, r.Number, r.ProjectID, r.Title, r.State, r.PullRequestUrl, r.CreatedBy, r.Waived))
	}
	chain, err := q.ListDependencyChain(ctx, out.Id)
	if err != nil {
		return fmt.Errorf("list the chain: %w", err)
	}
	for _, r := range chain {
		out.BlockedByIndirect = append(out.BlockedByIndirect, dependencyOf(r.ID, r.Number, r.ProjectID, r.Title, r.State, r.PullRequestUrl, r.CreatedBy, false))
	}
	return nil
}

// setDependencies replaces the links of a task of a person with the list. A
// link that stays keeps its author and its waiver. A refused link fails the
// whole change.
func setDependencies(ctx context.Context, tx *engine.Tx, row sqlcgen.Task, list []uuid.UUID) error {
	existing, err := tx.Queries().ListDependencyIDs(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("list dependencies: %w", err)
	}
	var add, remove []uuid.UUID
	for _, id := range list {
		if !slices.Contains(existing, id) {
			add = append(add, id)
		}
	}
	for _, id := range existing {
		if !slices.Contains(list, id) {
			remove = append(remove, id)
		}
	}
	_, refused, err := tx.ChangeDependencies(ctx, row, add, remove, engine.CreatorUser)
	if err != nil {
		return err
	}
	if len(refused) == 0 {
		return nil
	}
	fields := make([]gen.FieldError, 0, len(refused))
	for _, r := range refused {
		detail := r.Detail
		if detail == "" {
			detail = r.ID.String()
		}
		fields = append(fields, problem.FieldWithDetail("blocked_by", r.Code, detail))
	}
	return problem.Invalid(fields...)
}

// search turns the parameter q into the part of a title and the task number it
// may name, with or without "#".
func search(q *string) (*string, *int64) {
	if q == nil {
		return nil, nil
	}
	text := strings.TrimSpace(*q)
	if text == "" {
		return nil, nil
	}
	if n, err := strconv.ParseInt(strings.TrimPrefix(text, "#"), 10, 64); err == nil {
		return &text, &n
	}
	return &text, nil
}
