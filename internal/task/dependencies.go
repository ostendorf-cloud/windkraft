// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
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

// attachLinks fills what the summaries take from other rows, blocked_by,
// report_count, priority_group and the hold, with one query each.
func attachLinks(ctx context.Context, q *sqlcgen.Queries, summaries ...*gen.TaskSummary) error {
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
	counts, err := q.CountReportsOfTasks(ctx, ids)
	if err != nil {
		return fmt.Errorf("count reports: %w", err)
	}
	reported := map[uuid.UUID]int{}
	for _, c := range counts {
		reported[c.TaskID] = int(c.Reporters)
	}
	holds, err := holdsOf(ctx, q, ids)
	if err != nil {
		return err
	}
	byTask := map[uuid.UUID][]gen.TaskDependency{}
	for _, r := range rows {
		byTask[r.TaskID] = append(byTask[r.TaskID], dependencyOf(r.ID, r.Number, r.ProjectID, r.Title, r.State, r.PullRequestUrl, r.CreatedBy, r.Waived))
	}
	projects := make([]uuid.UUID, 0, len(summaries))
	for _, s := range summaries {
		projects = append(projects, s.ProjectId)
	}
	groups, err := priorityGroupsOf(ctx, q, projects)
	if err != nil {
		return err
	}
	for _, s := range summaries {
		s.PriorityGroup = groups[s.ProjectId]
		s.ReportCount = 1 + reported[s.Id]
		s.Hold = holds[s.Id]
		if d := byTask[s.Id]; d != nil {
			s.BlockedBy = d
		}
	}
	return nil
}

// priorityGroupsOf returns the priority group each of the projects counts in.
// Without any group there is none, so the map is empty.
func priorityGroupsOf(ctx context.Context, q *sqlcgen.Queries, projects []uuid.UUID) (map[uuid.UUID]*gen.PriorityGroupPlace, error) {
	rows, err := q.ListProjectGroupNumbers(ctx, projects)
	if err != nil {
		return nil, fmt.Errorf("list the priority groups of projects: %w", err)
	}
	out := map[uuid.UUID]*gen.PriorityGroupPlace{}
	for _, r := range rows {
		if r.HasGroups {
			out[r.ProjectID] = &gen.PriorityGroupPlace{Number: int(r.GroupNumber), Name: r.GroupName}
		}
	}
	return out, nil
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
	groups, err := priorityGroupsOf(ctx, q, []uuid.UUID{out.ProjectId})
	if err != nil {
		return err
	}
	out.PriorityGroup = groups[out.ProjectId]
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

// setDependencies replaces the links of a task with the list of the actor. A
// link that stays keeps its author and its waiver. A refused link fails the
// whole change.
func setDependencies(ctx context.Context, tx *engine.Tx, actor engine.Actor, row sqlcgen.Task, list []uuid.UUID) error {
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
	_, refused, err := tx.ChangeDependencies(ctx, row, add, remove, actor.Creator())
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

// fillReports fills the reports of a task in the full form and the original of
// a duplicate.
func fillReports(ctx context.Context, q *sqlcgen.Queries, out *gen.Task) error {
	counts, err := q.CountReportsOfTasks(ctx, []uuid.UUID{out.Id})
	if err != nil {
		return fmt.Errorf("count reports: %w", err)
	}
	out.ReportCount = 1
	for _, c := range counts {
		out.ReportCount += int(c.Reporters)
	}
	rows, err := q.ListReportsOfTask(ctx, out.Id)
	if err != nil {
		return fmt.Errorf("list reports: %w", err)
	}
	out.Reports = make([]gen.TaskReporter, 0, len(rows))
	for _, r := range rows {
		out.Reports = append(out.Reports, gen.TaskReporter{
			Task:      gen.TaskReference{Id: r.ID, Number: int(r.Number), ProjectId: r.ProjectID, Title: r.Title, State: gen.TaskState(r.State)},
			Duplicate: r.Duplicate, CreatedAt: r.CreatedAt,
		})
	}
	original, err := q.GetDuplicateOf(ctx, out.Id)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the original: %w", err)
	}
	out.DuplicateOf = &gen.TaskReference{Id: original.ID, Number: int(original.Number), ProjectId: original.ProjectID, Title: original.Title, State: gen.TaskState(original.State)}
	return nil
}
