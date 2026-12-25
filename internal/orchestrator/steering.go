// SPDX-License-Identifier: Elastic-2.0

package orchestrator

// The actions that steer projects and runners. Of both the orchestrator changes
// a few named fields only, and every other difference is closed to it.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/project"
	"github.com/ostendorf-cloud/windkraft/internal/runners"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

var (
	errProjectFields = closed("Of a project the orchestrator changes only the workflow and the priority group.")
	errRunnerFields  = closed("Of a runner the orchestrator changes only enabled and the slots of a capacity the runner has. " +
		"Send the whole runner as it is, without hours.")
	errSameWorkflow = problem.InvalidState("The project has this workflow already")
	errSameGroup    = problem.InvalidState("The project is in this priority group already")
	errSameRunner   = problem.InvalidState("The runner has these values already")
	errHostBusy     = problem.InvalidState("An operation of the host of the runner runs, so the runner is not paused or resumed until it ended")
)

// workflowValue is the workflow of a project before or after a switch.
type workflowValue struct {
	WorkflowID uuid.UUID `json:"workflow_id"`
}

// workflowBefore also names what the switch changes about the stops for a
// person: the steps it takes away and the merge steps it brings.
type workflowBefore struct {
	WorkflowID         uuid.UUID `json:"workflow_id"`
	RemovedPersonSteps []string  `json:"removed_person_steps"`
	AddedMergeSteps    []string  `json:"added_merge_steps"`
}

// asks reports whether a person has to decide on the switch.
func (b workflowBefore) asks() bool { return len(b.RemovedPersonSteps)+len(b.AddedMergeSteps) > 0 }

// groupValue is the priority group of a project, nil without one.
type groupValue struct {
	PriorityGroupID *uuid.UUID `json:"priority_group_id"`
}

// runnerChange holds only the values of a runner that an action changes, so a
// proposal does not break when a person changes something else. It is the
// request of the log and its values before and after.
type runnerChange struct {
	Enabled  *bool           `json:"enabled,omitempty"`
	Capacity []runners.Slots `json:"capacity,omitempty"`
}

// removedPersonSteps returns the names of the steps that stop for a person and
// that the steps of the new workflow lack: no step with the same key that stops
// in the same way, one that only a person may decide any more, one that now
// ends without questions, or one that a task of a person now skips. A check step
// that waits for the merge of a person is such a stop too.
func removedPersonSteps(current, next []gen.Step) []string {
	out := []string{}
	for _, s := range current {
		if s.Human == nil && !does(s, gen.WaitForMerge) {
			continue
		}
		i := slices.IndexFunc(next, func(n gen.Step) bool { return n.Key == s.Key })
		if i < 0 || weakens(s, next[i]) {
			out = append(out, s.Name)
		}
	}
	return out
}

// weakens reports whether the new step stops for a person less than the old one.
func weakens(old, next gen.Step) bool {
	if !isSet(old.SkipForUserTasks) && isSet(next.SkipForUserTasks) {
		return true
	}
	if old.Human == nil {
		return !does(next, gen.WaitForMerge)
	}
	return next.Human == nil || next.Human.Kind != old.Human.Kind ||
		isSet(old.Human.PersonOnly) && !isSet(next.Human.PersonOnly) ||
		!isSet(old.Human.SkipWithoutQuestions) && isSet(next.Human.SkipWithoutQuestions)
}

// addedMergeSteps returns the names of the steps that merge without a person,
// when the current workflow has none: it may leave the merge to a person.
func addedMergeSteps(current, next []gen.Step) []string {
	out := []string{}
	merges := func(s gen.Step) bool { return does(s, gen.MergePullRequest) }
	if slices.ContainsFunc(current, merges) {
		return out
	}
	for _, s := range next {
		if merges(s) {
			out = append(out, s.Name)
		}
	}
	return out
}

func does(s gen.Step, action gen.CheckAction) bool { return s.Check != nil && s.Check.Action == action }

func isSet(b *bool) bool { return b != nil && *b }

func lockProject(ctx context.Context, q *sqlcgen.Queries, id *uuid.UUID) (sqlcgen.Project, error) {
	if id == nil {
		return sqlcgen.Project{}, problem.ErrNotFound
	}
	row, err := q.GetProjectForUpdate(ctx, *id)
	if db.IsNoRows(err) {
		return row, problem.ErrNotFound
	}
	if err != nil {
		return row, fmt.Errorf("lock project: %w", err)
	}
	return row, nil
}

// stepsOf holds the workflow, so it does not change under the check, and reads
// its newest steps.
func stepsOf(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) ([]gen.Step, error) {
	if _, err := q.GetWorkflowForShare(ctx, id); db.IsNoRows(err) {
		return nil, problem.Invalid(problem.Field("workflow_id", gen.UnknownWorkflow))
	} else if err != nil {
		return nil, fmt.Errorf("get workflow: %w", err)
	}
	v, err := workflow.Newest(ctx, q, id)
	if err != nil {
		return nil, err
	}
	return v.Steps, nil
}

// switchOf locks the project and reads what a switch to the workflow replaces.
func switchOf(ctx context.Context, q *sqlcgen.Queries, project *uuid.UUID, to uuid.UUID) (workflowBefore, error) {
	row, err := lockProject(ctx, q, project)
	if err != nil {
		return workflowBefore{}, err
	}
	next, err := stepsOf(ctx, q, to)
	if err != nil {
		return workflowBefore{}, err
	}
	current, err := stepsOf(ctx, q, row.WorkflowID)
	if err != nil {
		return workflowBefore{}, err
	}
	return workflowBefore{
		WorkflowID: row.WorkflowID, RemovedPersonSteps: removedPersonSteps(current, next), AddedMergeSteps: addedMergeSteps(current, next),
	}, nil
}

func (g *Gate) planProject(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[gen.ProjectUpdate](a)
	if err != nil {
		return plan{}, err
	}
	rest := body
	rest.WorkflowId = nil
	if rest != (gen.ProjectUpdate{}) {
		return plan{}, errProjectFields
	}
	if body.WorkflowId == nil {
		return plan{}, errSameWorkflow
	}
	before, err := switchOf(ctx, tx.Queries(), a.ProjectID, *body.WorkflowId)
	if err != nil {
		return plan{}, err
	}
	if before.WorkflowID == *body.WorkflowId {
		return plan{}, errSameWorkflow
	}
	return plan{
		key: gen.KeyProjects, before: before, ask: before.asks(),
		perform: func(ctx context.Context, tx *engine.Tx, _ engine.Actor) (performed, error) {
			out, err := g.updateProject(ctx, tx, *a.ProjectID, body)
			if err != nil {
				return performed{}, err
			}
			return performed{status: http.StatusOK, body: out, result: workflowValue{WorkflowID: out.WorkflowId}}, nil
		},
	}, nil
}

// updateProject changes a project and queues what follows the commit.
func (g *Gate) updateProject(ctx context.Context, tx *engine.Tx, id uuid.UUID, body gen.ProjectUpdate) (gen.Project, error) {
	change, err := g.projects.UpdateIn(ctx, tx.Queries(), id, body)
	if err != nil {
		return gen.Project{}, err
	}
	tx.After(func(ctx context.Context) { g.projects.Updated(ctx, change) })
	return change.Project, nil
}

// groupOf locks the priority groups and the project and reads its group.
func groupOf(ctx context.Context, q *sqlcgen.Queries, project *uuid.UUID) (groupValue, error) {
	// Before the row of the project, as every change of the groups takes them.
	if err := q.LockPriorityGroups(ctx); err != nil {
		return groupValue{}, fmt.Errorf("lock priority groups: %w", err)
	}
	row, err := lockProject(ctx, q, project)
	if err != nil {
		return groupValue{}, err
	}
	return groupValue{PriorityGroupID: row.PriorityGroupID}, nil
}

func (g *Gate) planPriorityGroup(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[gen.ProjectPriorityGroup](a)
	if err != nil {
		return plan{}, err
	}
	q := tx.Queries()
	before, err := groupOf(ctx, q, a.ProjectID)
	if err != nil {
		return plan{}, err
	}
	if sameID(before.PriorityGroupID, body.PriorityGroupId) {
		return plan{}, errSameGroup
	}
	if body.PriorityGroupId != nil {
		if _, err := q.GetPriorityGroup(ctx, *body.PriorityGroupId); db.IsNoRows(err) {
			return plan{}, problem.Invalid(problem.Field("priority_group_id", gen.UnknownPriorityGroup))
		} else if err != nil {
			return plan{}, fmt.Errorf("get priority group: %w", err)
		}
	}
	return plan{key: gen.KeyProjects, before: before, perform: func(ctx context.Context, tx *engine.Tx, _ engine.Actor) (performed, error) {
		out, err := g.setPriorityGroup(ctx, tx, *a.ProjectID, body.PriorityGroupId)
		if err != nil {
			return performed{}, err
		}
		return performed{status: http.StatusOK, body: out, result: groupValue{PriorityGroupID: out.PriorityGroupId}}, nil
	}}, nil
}

func (g *Gate) setPriorityGroup(ctx context.Context, tx *engine.Tx, id uuid.UUID, group *uuid.UUID) (gen.Project, error) {
	out, err := project.SetPriorityGroupIn(ctx, tx.Queries(), id, group)
	if err != nil {
		return out, err
	}
	tx.After(func(context.Context) { g.projects.GroupChanged(id) })
	return out, nil
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// decodeRunnerChange reads the request of the log of a runner: only the changed
// values, and no full RunnerWrite.
func decodeRunnerChange(raw []byte) (any, error) {
	var v runnerChange
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return v, nil
}

// lockedRunner is a runner held until the transaction ends.
type lockedRunner struct {
	row      sqlcgen.RunnersPublic
	capacity []sqlcgen.ListRunnerCapacitiesRow
}

func lockRunner(ctx context.Context, q *sqlcgen.Queries, id *uuid.UUID) (lockedRunner, error) {
	var out lockedRunner
	if id == nil {
		return out, problem.ErrNotFound
	}
	// The accounts first and then the runner row, as a replace of a person does.
	if err := lockAccounts(ctx, q); err != nil {
		return out, err
	}
	if _, err := q.GetRunnerEnabled(ctx, *id); db.IsNoRows(err) {
		return out, problem.ErrNotFound
	} else if err != nil {
		return out, fmt.Errorf("lock runner: %w", err)
	}
	var err error
	if out.row, err = q.GetRunner(ctx, *id); err != nil {
		return out, fmt.Errorf("get runner: %w", err)
	}
	if out.capacity, err = q.ListRunnerCapacities(ctx, []uuid.UUID{*id}); err != nil {
		return out, fmt.Errorf("list runner capacities: %w", err)
	}
	return out, nil
}

func (r lockedRunner) indexOf(agentType string, account *string) int {
	return slices.IndexFunc(r.capacity, func(c sqlcgen.ListRunnerCapacitiesRow) bool {
		return c.AgentType == agentType && sameText(c.Account, account)
	})
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// now returns the current values of what a change names. ok is false when the
// runner has a capacity of the change no more.
func (r lockedRunner) now(change runnerChange) (out runnerChange, ok bool) {
	if change.Enabled != nil {
		enabled := r.row.Enabled
		out.Enabled = &enabled
	}
	for _, c := range change.Capacity {
		i := r.indexOf(string(c.AgentType), c.Account)
		if i < 0 {
			return out, false
		}
		out.Capacity = append(out.Capacity, runners.Slots{AgentType: c.AgentType, Account: c.Account, Slots: int(r.capacity[i].Slots)})
	}
	return out, true
}

// changeOf compares a full write with the runner and returns the values that
// differ. Any difference but enabled and slots is closed to the orchestrator.
func (r lockedRunner) changeOf(body gen.RunnerWrite) (runnerChange, error) {
	var out runnerChange
	if body.Name != r.row.Name || body.ReadAccess != r.row.ReadAccess || len(body.Hours) != 0 ||
		(body.Priority != nil && *body.Priority != int(r.row.Priority)) || len(body.Capacity) != len(r.capacity) {
		return out, errRunnerFields
	}
	if body.Enabled != r.row.Enabled {
		out.Enabled = &body.Enabled
	}
	seen := make([]bool, len(r.capacity))
	for _, c := range body.Capacity {
		agentType := string(c.AgentType)
		i := -1
		if c.Account != nil {
			i = r.indexOf(agentType, c.Account)
		} else {
			// Without an account the entry means the only one of its program.
			for j, have := range r.capacity {
				if have.AgentType != agentType {
					continue
				}
				if i >= 0 {
					return out, errRunnerFields
				}
				i = j
			}
		}
		if i < 0 || seen[i] {
			return out, errRunnerFields
		}
		seen[i] = true
		if c.Slots != int(r.capacity[i].Slots) {
			out.Capacity = append(out.Capacity, runners.Slots{AgentType: c.AgentType, Account: r.capacity[i].Account, Slots: c.Slots})
		}
	}
	return out, nil
}

// checkHostBusy refuses a pause or resume while an operation of the host runs:
// an update pauses the runner itself, and a resume in the middle would start
// work on a host that is half updated.
func checkHostBusy(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, change runnerChange) error {
	if change.Enabled == nil {
		return nil
	}
	busy, err := q.RunnerHostBusy(ctx, id)
	if err != nil {
		return fmt.Errorf("look for an operation of the host: %w", err)
	}
	if busy {
		return errHostBusy
	}
	return nil
}

// planRunner plans a change of a runner: a full write of a request, or the
// stored change of a proposal.
func (g *Gate) planRunner(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	q := tx.Queries()
	r, err := lockRunner(ctx, q, a.RunnerID)
	if err != nil {
		return plan{}, err
	}
	var change runnerChange
	switch body := a.Body.(type) {
	case gen.RunnerWrite:
		if change, err = r.changeOf(body); err != nil {
			return plan{}, err
		}
	case runnerChange:
		change = body
	default:
		return plan{}, problem.Invalid(problem.Field("body", gen.Required))
	}
	before, ok := r.now(change)
	if !ok {
		return plan{}, errRunnerFields
	}
	if change.Enabled == nil && len(change.Capacity) == 0 {
		return plan{}, errSameRunner
	}
	id := *a.RunnerID
	if err := checkHostBusy(ctx, q, id, change); err != nil {
		return plan{}, err
	}
	return plan{
		key: gen.KeyRunners, before: before, request: change,
		perform: func(ctx context.Context, tx *engine.Tx, _ engine.Actor) (performed, error) {
			if err := g.changeRunner(ctx, tx, id, change); err != nil {
				return performed{}, err
			}
			out, err := g.runners.Read(ctx, tx.Queries(), id)
			if err != nil {
				return performed{}, err
			}
			return performed{status: http.StatusOK, body: out, result: change}, nil
		},
	}, nil
}

func (g *Gate) changeRunner(ctx context.Context, tx *engine.Tx, id uuid.UUID, change runnerChange) error {
	if err := runners.ChangeIn(ctx, tx.Queries(), id, change.Enabled, change.Capacity); err != nil {
		return err
	}
	tx.After(func(context.Context) { g.runners.Changed(id) })
	return nil
}
