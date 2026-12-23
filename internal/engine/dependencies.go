// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// maxDependencies is the most links a task has, as blocked_by in the API.
const maxDependencies = 50

// Dependency is a link of a task that is not waived to a task that is not done.
type Dependency struct {
	ID     uuid.UUID
	Number int64
	State  string
}

// RefusedLink says why a task cannot depend on another one.
type RefusedLink struct {
	ID   uuid.UUID
	Code gen.FieldErrorCode
	// Detail is the path of a cycle, or the number of a canceled task.
	Detail string
}

// ChangeDependencies removes and then adds tasks that a task depends on. It is
// the one place that changes links, for the handlers and for agent results. A
// link that cannot be added is returned and changes nothing: the task must
// exist, must not be canceled, must close no cycle and must stay within the
// limit of links. A link that exists
// already keeps its author and its waiver. The caller holds the lock of the
// task row. added holds the tasks the call linked.
func (t *Tx) ChangeDependencies(ctx context.Context, task sqlcgen.Task, add, remove []uuid.UUID, createdBy string) (added []uuid.UUID, refused []RefusedLink, err error) {
	if len(add) == 0 && len(remove) == 0 {
		return nil, nil, nil
	}
	q := t.q
	if err := q.LockDependencies(ctx); err != nil {
		return nil, nil, fmt.Errorf("lock the dependencies: %w", err)
	}
	wasHeld, err := q.IsTaskHeld(ctx, task.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("read whether the task is held: %w", err)
	}
	if len(remove) > 0 {
		if err := q.RemoveDependencies(ctx, sqlcgen.RemoveDependenciesParams{TaskID: task.ID, BlockedByIds: remove}); err != nil {
			return nil, nil, fmt.Errorf("remove dependencies: %w", err)
		}
	}
	targets := map[uuid.UUID]sqlcgen.ListDependencyTargetsRow{}
	if len(add) > 0 {
		rows, err := q.ListDependencyTargets(ctx, add)
		if err != nil {
			return nil, nil, fmt.Errorf("load the dependencies: %w", err)
		}
		for _, r := range rows {
			targets[r.ID] = r
		}
	}
	linked, err := q.ListDependencyIDs(ctx, task.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("list the dependencies: %w", err)
	}
	count := len(linked)
	for _, id := range add {
		target, ok := targets[id]
		switch {
		case !ok:
			refused = append(refused, RefusedLink{ID: id, Code: gen.UnknownTask})
			continue
		case target.State == StateCanceled:
			refused = append(refused, RefusedLink{ID: id, Code: gen.TaskCanceled, Detail: "#" + strconv.FormatInt(target.Number, 10)})
			continue
		}
		path, err := cycle(ctx, q, task, id, target.Number)
		if err != nil {
			return nil, nil, err
		}
		if path != "" {
			refused = append(refused, RefusedLink{ID: id, Code: gen.DependencyCycle, Detail: path})
			continue
		}
		if count >= maxDependencies && !slices.Contains(linked, id) {
			refused = append(refused, RefusedLink{ID: id, Code: gen.TooLong})
			continue
		}
		n, err := q.AddDependency(ctx, sqlcgen.AddDependencyParams{TaskID: task.ID, BlockedByID: id, CreatedBy: createdBy})
		if err != nil {
			return nil, nil, fmt.Errorf("add a dependency: %w", err)
		}
		if n > 0 {
			added = append(added, id)
			count++
		}
	}
	if wasHeld {
		held, err := q.IsTaskHeld(ctx, task.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("read whether the task is held: %w", err)
		}
		if !held {
			// The wait for a runner starts now, not when the task reached the step.
			now := t.s.now()
			if err := q.ResetStepEntered(ctx, sqlcgen.ResetStepEnteredParams{ID: task.ID, At: &now}); err != nil {
				return nil, nil, fmt.Errorf("restart the wait: %w", err)
			}
		}
	}
	if len(added) > 0 || len(remove) > 0 {
		t.TaskChanged(task)
		if err := t.publishTasks(ctx, slices.Concat(added, remove)); err != nil {
			return nil, nil, err
		}
		t.After(func(context.Context) { t.s.Wake() })
	}
	return added, refused, nil
}

// cycle returns the path that a link of the task to the blocker would close,
// such as "#12 → #15 → #12", or an empty text.
func cycle(ctx context.Context, q *sqlcgen.Queries, task sqlcgen.Task, blocker uuid.UUID, blockerNumber int64) (string, error) {
	self := "#" + strconv.FormatInt(task.Number, 10)
	if blocker == task.ID {
		return self + " → " + self, nil
	}
	edges, err := q.ListDependencyEdges(ctx, blocker)
	if err != nil {
		return "", fmt.Errorf("check for a cycle: %w", err)
	}
	next := map[uuid.UUID][]sqlcgen.ListDependencyEdgesRow{}
	for _, e := range edges {
		next[e.TaskID] = append(next[e.TaskID], e)
	}
	paths := map[uuid.UUID][]int64{blocker: {task.Number, blockerNumber}}
	for queue := []uuid.UUID{blocker}; len(queue) > 0; queue = queue[1:] {
		for _, e := range next[queue[0]] {
			if _, seen := paths[e.BlockedByID]; seen {
				continue
			}
			paths[e.BlockedByID] = append(slices.Clone(paths[queue[0]]), e.BlockedByNumber)
			if e.BlockedByID == task.ID {
				parts := make([]string, 0, len(paths[task.ID]))
				for _, n := range paths[task.ID] {
					parts = append(parts, "#"+strconv.FormatInt(n, 10))
				}
				return strings.Join(parts, " → "), nil
			}
			queue = append(queue, e.BlockedByID)
		}
	}
	return "", nil
}

// publishTasks publishes the tasks, so their pages and rows update.
func (t *Tx) publishTasks(ctx context.Context, ids []uuid.UUID) error {
	for _, id := range ids {
		row, err := t.q.GetTask(ctx, id)
		if db.IsNoRows(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("load task: %w", err)
		}
		t.TaskChanged(row)
	}
	return nil
}

// publishDependents publishes the tasks that depend on a task, after its state
// changed.
func (t *Tx) publishDependents(ctx context.Context, id uuid.UUID) error {
	rows, err := t.q.ListDependentIDs(ctx, id)
	if err != nil {
		return fmt.Errorf("list the dependents: %w", err)
	}
	for _, r := range rows {
		pid, tid := r.ProjectID, r.ID
		t.Publish(events.Event{Kind: events.KindTask, ID: tid, TaskID: &tid, ProjectID: &pid})
	}
	return nil
}

// holds moves the held tasks with a canceled dependency to needs attention and
// remembers which tasks a dependency holds in this pass.
func (t *tick) holds(ctx context.Context, q *sqlcgen.Queries) error {
	var errs []error
	canceled, err := q.ListHeldWithCanceledDependency(ctx)
	if err != nil {
		return fmt.Errorf("list canceled dependencies: %w", err)
	}
	for _, id := range canceled {
		if err := t.s.attentionForCanceled(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("task %s: %w", id, err))
		}
	}
	held, err := q.ListHeldTaskIDs(ctx)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("list held tasks: %w", err))...)
	}
	t.held = make(map[uuid.UUID]bool, len(held))
	for _, id := range held {
		t.held[id] = true
	}
	return errors.Join(errs...)
}

// attentionForCanceled moves a held task to needs attention when a dependency
// is still canceled under the lock of the task.
func (s *Service) attentionForCanceled(ctx context.Context, taskID uuid.UUID) error {
	err := s.Do(ctx, func(tx *Tx) error {
		row, snap, steps, err := tx.Snapshot(ctx, taskID, true)
		if err != nil {
			return err
		}
		if !snap.heldBy(steps) {
			return nil
		}
		i := slices.IndexFunc(snap.Dependencies, func(d Dependency) bool { return d.State == StateCanceled })
		if i < 0 {
			return nil
		}
		_, err = tx.TransitionFrom(ctx, row, snap, steps, Command{
			Kind: CmdAttention, Reason: ReasonDependencyCanceled,
			Detail: fmt.Sprintf("#%d was canceled.", snap.Dependencies[i].Number),
		})
		return err
	})
	if isInvalidState(err) {
		return nil
	}
	return err
}

// wantedLink is a task an agent result names as a dependency: by its number, or
// with id set for a new task of the same result.
type wantedLink struct {
	number int64
	id     uuid.UUID
	// name says in a note which entry of the result is meant.
	name string
}

// linkOfAgent adds the dependencies an agent result names to a task. A link
// that cannot be added is skipped with a note on the task, and the result still
// counts.
func (r *ReportsHandler) linkOfAgent(ctx context.Context, tx *Tx, task sqlcgen.Task, step gen.Step, wanted []wantedLink) error {
	q := tx.Queries()
	ids := make([]uuid.UUID, 0, len(wanted))
	names := map[uuid.UUID]string{}
	for _, w := range wanted {
		id := w.id
		if id == uuid.Nil {
			found, err := q.GetTaskByNumber(ctx, w.number)
			if db.IsNoRows(err) {
				if err := r.note(ctx, tx, task, step, CodeDependencyIgnored, w.name+": the task does not exist."); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return fmt.Errorf("look up a dependency: %w", err)
			}
			id = found.ID
		}
		if _, seen := names[id]; !seen {
			ids = append(ids, id)
			names[id] = w.name
		}
	}
	added, refused, err := tx.ChangeDependencies(ctx, task, ids, nil, CreatorAgent)
	if err != nil {
		return err
	}
	for _, id := range added {
		if err := r.note(ctx, tx, task, step, CodeDependencyAdded, names[id]); err != nil {
			return err
		}
	}
	for _, f := range refused {
		reason := "the task does not exist."
		switch f.Code { //nolint:exhaustive // ChangeDependencies refuses with four codes.
		case gen.TooLong:
			reason = "the task already waits for " + strconv.Itoa(maxDependencies) + " tasks."
		case gen.TaskCanceled:
			reason = "the task is canceled."
		case gen.DependencyCycle:
			reason = "it closes the cycle " + f.Detail + "."
		}
		if err := r.note(ctx, tx, task, step, CodeDependencyIgnored, names[f.ID]+": "+reason); err != nil {
			return err
		}
	}
	return nil
}

// wantedByNumber lists the links an agent names by number.
func wantedByNumber(numbers *[]int) []wantedLink {
	if numbers == nil {
		return nil
	}
	out := make([]wantedLink, 0, len(*numbers))
	for _, n := range *numbers {
		out = append(out, wantedLink{number: int64(n), name: "#" + strconv.Itoa(n)})
	}
	return out
}

// linkNewTasks adds the dependencies of the new tasks of a result, after all of
// them exist, so one can name another by its position. An entry of created
// without an ID was not created.
func (r *ReportsHandler) linkNewTasks(ctx context.Context, tx *Tx, step gen.Step, news []gen.NewTask, created []sqlcgen.Task) error {
	for i, n := range news {
		if created[i].ID == uuid.Nil {
			continue
		}
		wanted := wantedByNumber(n.BlockedBy)
		if n.BlockedByNew != nil {
			for _, pos := range *n.BlockedByNew {
				name := fmt.Sprintf("new_tasks[%d]", pos)
				if pos < 0 || pos >= len(created) {
					if err := r.note(ctx, tx, created[i], step, CodeDependencyIgnored, name+": the list has no such task."); err != nil {
						return err
					}
					continue
				}
				if created[pos].ID == uuid.Nil {
					if err := r.note(ctx, tx, created[i], step, CodeDependencyIgnored, name+": the task was not created."); err != nil {
						return err
					}
					continue
				}
				wanted = append(wanted, wantedLink{id: created[pos].ID, name: "#" + strconv.FormatInt(created[pos].Number, 10)})
			}
		}
		if len(wanted) == 0 {
			continue
		}
		if err := r.linkOfAgent(ctx, tx, created[i], step, wanted); err != nil {
			return err
		}
	}
	return nil
}
