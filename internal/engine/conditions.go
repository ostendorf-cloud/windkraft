// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/condition"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// DefaultConditionDeadline is how long a condition may stay open when the plan
// names no deadline.
const DefaultConditionDeadline = 7 * 24 * time.Hour

// Edge says that the task with the number From waits for the task To.
type Edge struct{ From, To int64 }

// CheckCycles looks for a cycle in the task_done edges. It returns the numbers of
// the tasks of the first cycle it finds, with the first number repeated at the
// end, or nil. The search is deterministic: it starts at the lowest number.
func CheckCycles(edges []Edge) []int64 {
	next := map[int64][]int64{}
	for _, e := range edges {
		next[e.From] = append(next[e.From], e.To)
	}
	nodes := make([]int64, 0, len(next))
	for n, to := range next {
		slices.Sort(to)
		nodes = append(nodes, n)
	}
	slices.Sort(nodes)

	const (
		visiting = 1
		done     = 2
	)
	state := map[int64]int{}
	var path []int64
	var walk func(n int64) []int64
	walk = func(n int64) []int64 {
		state[n] = visiting
		path = append(path, n)
		for _, m := range next[n] {
			switch state[m] {
			case visiting:
				at := slices.Index(path, m)
				cycle := slices.Clone(path[at:])
				return append(cycle, m)
			case 0:
				if c := walk(m); c != nil {
					return c
				}
			}
		}
		path = path[:len(path)-1]
		state[n] = done
		return nil
	}
	for _, n := range nodes {
		if state[n] == 0 {
			if c := walk(n); c != nil {
				return c
			}
		}
	}
	return nil
}

func cycleProblem(cycle []int64) error {
	parts := make([]string, len(cycle))
	for i, n := range cycle {
		parts[i] = "#" + strconv.FormatInt(n, 10)
	}
	e := *problem.Invalid(problem.FieldWithDetail("tasks", gen.InvalidFormat, "The conditions wait on each other in a cycle: "+strings.Join(parts, " → ")))
	e.Detail = "The conditions wait on each other in a cycle: " + strings.Join(parts, " → ")
	return &e
}

// PlannedTask is a task of a plan after it was created or found.
type PlannedTask struct {
	Key    string
	Reused bool
	Task   sqlcgen.Task
}

// CreatePlan creates or reuses every task of the plan of an initiative inside
// the transaction and adds the conditions. The caller holds the lock of the
// initiative and moves its state afterwards. A plan that is not valid creates
// nothing, because the caller rolls the transaction back.
func (s *Service) CreatePlan(ctx context.Context, tx *Tx, initiativeID uuid.UUID, plan gen.InitiativePlan) ([]PlannedTask, error) {
	q := tx.Queries()
	allowed, err := q.ListApprovedVersionProjectIDs(ctx, initiativeID)
	if err != nil {
		return nil, fmt.Errorf("list projects of the approved version: %w", err)
	}
	if err := checkPlan(plan, allowed); err != nil {
		return nil, err
	}

	byKey := map[string]sqlcgen.Task{}
	results := make([]PlannedTask, 0, len(plan.Tasks))
	for i, pt := range plan.Tasks {
		existing, err := q.GetOpenTaskByAimKey(ctx, sqlcgen.GetOpenTaskByAimKeyParams{ProjectID: pt.ProjectId, AimKey: &pt.Key})
		var row sqlcgen.Task
		reused := false
		switch {
		case err == nil:
			reused = true
			if existing.InitiativeID == nil {
				if err := q.SetTaskInitiativeIfNone(ctx, sqlcgen.SetTaskInitiativeIfNoneParams{ID: existing.ID, InitiativeID: &initiativeID}); err != nil {
					return nil, fmt.Errorf("join task to initiative: %w", err)
				}
			}
			if row, err = q.GetTask(ctx, existing.ID); err != nil {
				return nil, fmt.Errorf("load task: %w", err)
			}
			tx.TaskChanged(row)
		case db.IsNoRows(err):
			priority := string(gen.Normal)
			if pt.Priority != nil {
				priority = string(*pt.Priority)
			}
			if row, err = s.createPlannedTask(ctx, tx, pt, initiativeID, priority); err != nil {
				return nil, fmt.Errorf("tasks[%d]: %w", i, err)
			}
		default:
			return nil, fmt.Errorf("find open task by aim key: %w", err)
		}
		byKey[pt.Key] = row
		results = append(results, PlannedTask{Key: pt.Key, Reused: reused, Task: row})
	}

	ids := make([]uuid.UUID, 0, len(results))
	for _, r := range results {
		ids = append(ids, r.Task.ID)
	}
	have, err := q.ListConditionsOfTasks(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list conditions: %w", err)
	}
	now := s.now()
	for i, pt := range plan.Tasks {
		row := byKey[pt.Key]
		for j, c := range ptConditions(pt) {
			p, err := conditionParams(ctx, q, row, c, byKey, now)
			if err != nil {
				return nil, withIndex(err, i, j)
			}
			if p.DependsOnTaskID != nil && *p.DependsOnTaskID == row.ID {
				return nil, cycleProblem([]int64{row.Number, row.Number})
			}
			if slices.ContainsFunc(have, func(h sqlcgen.ListConditionsOfTasksRow) bool { return sameCondition(h, p) }) {
				continue // A repeated plan adds no second copy.
			}
			if _, err := q.InsertTaskCondition(ctx, p); err != nil {
				return nil, fmt.Errorf("insert condition: %w", err)
			}
		}
	}

	edges, err := q.ListConditionEdges(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list condition edges: %w", err)
	}
	list := make([]Edge, 0, len(edges))
	for _, e := range edges {
		list = append(list, Edge{From: e.TaskNumber, To: e.DependsOnNumber})
	}
	if cycle := CheckCycles(list); cycle != nil {
		return nil, cycleProblem(cycle)
	}
	return results, nil
}

func ptConditions(pt gen.PlannedTask) []gen.ConditionWrite {
	if pt.Conditions == nil {
		return nil
	}
	return *pt.Conditions
}

// withIndex puts the position of a condition into the field of a validation error.
func withIndex(err error, task, cond int) error {
	pe, ok := err.(*problem.Error) //nolint:errorlint // The error is made in this file.
	if !ok {
		return err
	}
	e := *pe
	e.Fields = slices.Clone(pe.Fields)
	for i := range e.Fields {
		e.Fields[i].Field = fmt.Sprintf("tasks[%d].conditions[%d].%s", task, cond, e.Fields[i].Field)
	}
	return &e
}

func sameCondition(h sqlcgen.ListConditionsOfTasksRow, p sqlcgen.InsertTaskConditionParams) bool {
	eq := func(a, b *string) bool { return deref(a) == deref(b) }
	same := func(a, b *uuid.UUID) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
	return h.TaskID == p.TaskID && h.Kind == p.Kind && same(h.DependsOnTaskID, p.DependsOnTaskID) &&
		eq(h.Target, p.Target) && eq(h.Expect, p.Expect) && eq(h.JsonField, p.JsonField)
}

// checkPlan applies the rules of the plan that need no database but the
// projects of the approved version.
func checkPlan(plan gen.InitiativePlan, allowed []uuid.UUID) error {
	var fields []gen.FieldError
	keys := map[string]bool{}
	for i, pt := range plan.Tasks {
		f := func(name string) string { return fmt.Sprintf("tasks[%d].%s", i, name) }
		if keys[pt.Key] {
			fields = append(fields, problem.Field(f("key"), gen.NotUnique))
		}
		keys[pt.Key] = true
		if !slices.Contains(allowed, pt.ProjectId) {
			fields = append(fields, problem.FieldWithDetail(f("project_id"), gen.UnknownProject, "The project is not a project of the approved version of the concept."))
		}
	}
	for i, pt := range plan.Tasks {
		for j, c := range ptConditions(pt) {
			f := func(name string) string { return fmt.Sprintf("tasks[%d].conditions[%d].%s", i, j, name) }
			if string(c.Kind) == condition.TaskDone {
				if (c.TaskKey == nil) == (c.TaskNumber == nil) {
					fields = append(fields, problem.FieldWithDetail(f("task_key"), gen.Required, "Name either task_key or task_number."))
				}
				if c.TaskKey != nil && !keys[*c.TaskKey] {
					fields = append(fields, problem.FieldWithDetail(f("task_key"), gen.InvalidFormat, "No task of this plan has this key."))
				}
				if c.Target != nil || c.Expect != nil || c.JsonField != nil {
					fields = append(fields, problem.FieldWithDetail(f("kind"), gen.InvalidFormat, "A task_done condition names only a task."))
				}
				continue
			}
			if c.TaskKey != nil || c.TaskNumber != nil {
				fields = append(fields, problem.FieldWithDetail(f("task_key"), gen.InvalidFormat, "Only a task_done condition names a task."))
			}
			if p := condition.Check(string(c.Kind), deref(c.Target), deref(c.Expect), deref(c.JsonField)); p != nil {
				fields = append(fields, problem.FieldWithDetail(f(p.Field), gen.InvalidFormat, p.Detail))
			}
		}
	}
	if len(fields) > 0 {
		return problem.Invalid(fields...)
	}
	return nil
}

// conditionParams builds the row of one condition of a plan.
func conditionParams(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task, c gen.ConditionWrite, byKey map[string]sqlcgen.Task, now time.Time) (sqlcgen.InsertTaskConditionParams, error) {
	hours := 168
	if c.DeadlineHours != nil {
		hours = *c.DeadlineHours
	}
	p := sqlcgen.InsertTaskConditionParams{
		TaskID: row.ID, Kind: string(c.Kind), DeadlineAt: now.Add(time.Duration(hours) * time.Hour),
	}
	if string(c.Kind) != condition.TaskDone {
		p.Target, p.Expect, p.JsonField = emptyToNil(c.Target), emptyToNil(c.Expect), emptyToNil(c.JsonField)
		return p, nil
	}
	if c.TaskKey != nil {
		dep := byKey[*c.TaskKey]
		p.DependsOnTaskID = &dep.ID
		return p, nil
	}
	dep, err := q.GetTaskByNumber(ctx, int64(*c.TaskNumber))
	if db.IsNoRows(err) {
		return p, problem.Invalid(problem.FieldWithDetail("task_number", gen.InvalidFormat, "No task has this number."))
	}
	if err != nil {
		return p, fmt.Errorf("load task %d: %w", *c.TaskNumber, err)
	}
	p.DependsOnTaskID = &dep.ID
	return p, nil
}

func emptyToNil(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// createPlannedTask creates a task of a plan. It starts through the workflow, so
// a task of an initiative never waits for the triage of a person.
func (s *Service) createPlannedTask(ctx context.Context, tx *Tx, pt gen.PlannedTask, initiativeID uuid.UUID, priority string) (sqlcgen.Task, error) {
	q := tx.Queries()
	locked, err := q.GetProjectForShareTask(ctx, pt.ProjectId)
	if db.IsNoRows(err) {
		return sqlcgen.Task{}, problem.Invalid(problem.Field("project_id", gen.UnknownProject))
	}
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("lock project: %w", err)
	}
	if locked.Archived {
		return sqlcgen.Task{}, problem.Invalid(problem.Field("project_id", gen.ArchivedProject))
	}
	p, err := q.GetProject(ctx, pt.ProjectId)
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("load project: %w", err)
	}
	wf, err := q.GetWorkflow(ctx, p.WorkflowID)
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("load workflow: %w", err)
	}
	if _, err := workflow.Load(wf.Document); err != nil {
		return sqlcgen.Task{}, fmt.Errorf("load workflow %s: %w", wf.ID, err)
	}
	row, err := q.InsertTask(ctx, sqlcgen.InsertTaskParams{
		ProjectID: pt.ProjectId, Title: pt.Title, Description: pt.Description, Priority: priority,
		State: StateNew, CreatedBy: CreatorAgent, InitiativeID: &initiativeID, AimKey: &pt.Key,
	})
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("insert task: %w", err)
	}
	tx.TaskCreated(row)
	return row, nil
}
