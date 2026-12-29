// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/task"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// back is the way back of one entry: whether there is one, what it needs and
// what it does.
type back struct {
	reason  gen.OrchestratorTakeBackReason // empty when possible
	comment bool
	confirm bool
	apply   func(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, req takeBackRequest) (result map[string]any, err error)
}

type takeBackRequest struct {
	person  uuid.UUID
	comment string
	confirm bool
}

func none(reason gen.OrchestratorTakeBackReason) back { return back{reason: reason} }

func (b back) api() gen.OrchestratorTakeBack {
	if b.reason != "" {
		r := b.reason
		return gen.OrchestratorTakeBack{Reason: &r}
	}
	return gen.OrchestratorTakeBack{Possible: true, CommentRequired: b.comment, ConfirmRequired: b.confirm}
}

// errChanged keeps a later change of a person.
var errChanged = problem.Conflict("The value changed since the action, so it stays")

func decode[T any](raw []byte) (T, error) {
	var v T
	if len(raw) == 0 {
		return v, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, fmt.Errorf("read the log entry: %w", err)
	}
	return v, nil
}

// wayBack says how an entry is taken back.
func (g *Gate) wayBack(ctx context.Context, q *sqlcgen.Queries, l sqlcgen.OrchestratorLog) (back, error) {
	if l.State != string(gen.EntryDone) {
		return none(gen.TakeBackNotDone), nil
	}
	switch l.Operation {
	case opCreateRule:
		return back{apply: disableRule}, nil
	case opUpdateRule:
		return back{apply: restoreRule}, nil
	case opRespondToTask:
		return g.wayBackAnswer(ctx, q, l)
	case opCancelTask:
		return back{apply: restoreCanceled}, nil
	case opHoldTask:
		return wayBackHold(ctx, q, l)
	case opCreateTask:
		return wayBackCreated(ctx, q, l)
	case opUpdateTask:
		return wayBackUpdate(ctx, q, l)
	case opSetTargetRelease:
		return back{apply: restoreReleases}, nil
	case opReplaceBudgets:
		return back{apply: restoreBudgets}, nil
	case opRequestOpinions:
		return g.wayBackRound(ctx, q, l)
	case opDeferTask, opActivateTask:
		return wayBackBacklog(ctx, q, l)
	case opUpdateProject:
		return back{apply: g.restoreWorkflow}, nil
	case opSetPriorityGroup:
		return back{apply: g.restoreGroup}, nil
	case opReplaceRunner:
		return g.wayBackRunner(ctx, q, l)
	case opReplaceWorkflow:
		v, err := decode[stepValues](l.Result)
		if err != nil || len(v.Steps) == 0 {
			return none(gen.TakeBackNoWayBack), err
		}
		return back{apply: g.restoreSteps}, nil
	}
	return none(gen.TakeBackNoWayBack), nil
}

// wayBackHold ends exactly the hold the action set, while it is open.
func wayBackHold(ctx context.Context, q *sqlcgen.Queries, l sqlcgen.OrchestratorLog) (back, error) {
	after, err := decode[holdValue](l.Result)
	if err != nil {
		return back{}, err
	}
	if after.HoldID == nil || l.TaskID == nil {
		return none(gen.TakeBackNoWayBack), nil
	}
	hold, err := q.GetHold(ctx, *after.HoldID)
	if db.IsNoRows(err) {
		return none(gen.TakeBackHoldEnded), nil
	}
	if err != nil {
		return back{}, fmt.Errorf("read the hold: %w", err)
	}
	if hold.EndedAt != nil {
		return none(gen.TakeBackHoldEnded), nil
	}
	return back{apply: func(ctx context.Context, tx *engine.Tx, _ sqlcgen.OrchestratorLog, _ takeBackRequest) (map[string]any, error) {
		// Read again under the lock of the task: it may have ended meanwhile.
		open, err := tx.OpenHold(ctx, hold.TaskID)
		if err != nil {
			return nil, err
		}
		if open != *after.HoldID {
			return nil, errChanged
		}
		return nil, tx.EndHold(ctx, hold.TaskID, engine.HoldTakenBack)
	}}, nil
}

// wayBackBacklog covers a park and a start: it does the other one as the person,
// until somebody parked or started the task since.
func wayBackBacklog(ctx context.Context, q *sqlcgen.Queries, l sqlcgen.OrchestratorLog) (back, error) {
	reason, err := backlogChanged(ctx, q, l)
	if err != nil {
		return back{}, err
	}
	if reason != "" {
		return none(reason), nil
	}
	return back{apply: restoreBacklog}, nil
}

// backlogChanged says why a park or a start cannot be taken back, or nothing. It
// compares stays in the backlog and no times: a started task goes on by itself.
func backlogChanged(ctx context.Context, q *sqlcgen.Queries, l sqlcgen.OrchestratorLog) (gen.OrchestratorTakeBackReason, error) {
	after, err := decode[backlogResult](l.Result)
	if err != nil {
		return "", err
	}
	if after.BacklogStayID == nil || l.TaskID == nil {
		return gen.TakeBackNoWayBack, nil
	}
	row, err := q.GetTask(ctx, *l.TaskID)
	if err != nil {
		return "", fmt.Errorf("get task: %w", err)
	}
	if finished(row.State) {
		return gen.TakeBackTaskFinished, nil
	}
	stay, err := q.GetNewestBacklogStay(ctx, row.ID)
	if db.IsNoRows(err) {
		return gen.TakeBackBacklogChanged, nil
	}
	if err != nil {
		return "", fmt.Errorf("read the stay in the backlog: %w", err)
	}
	// A park holds while the task is still in the stay it opened.
	if stay.ID != *after.BacklogStayID || (l.Operation == opDeferTask && stay.EndedAt != nil) {
		return gen.TakeBackBacklogChanged, nil
	}
	return "", nil
}

func restoreBacklog(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, req takeBackRequest) (map[string]any, error) {
	row, err := lockTask(ctx, tx.Queries(), l.TaskID)
	if err != nil {
		return nil, err
	}
	// Checked again under the lock: the task may have changed meanwhile.
	reason, err := backlogChanged(ctx, tx.Queries(), l)
	if err != nil {
		return nil, err
	}
	if reason != "" {
		return nil, refusedBack(reason)
	}
	prepare := task.PrepareActivate()
	if l.Operation == opActivateTask {
		prepare = task.PrepareDefer()
	}
	person := engine.Person(&req.person)
	if _, err = task.Act(ctx, tx, person, row.ID, prepare); err != nil {
		return nil, err
	}
	if l.Operation != opActivateTask {
		return nil, nil
	}
	// The hold keeps a later turn from starting the task again. A park ends every
	// hold the task had before.
	_, err = tx.Hold(ctx, row.ID, person, takeBackHoldReason(req.comment), nil)
	return nil, err
}

// takeBackHoldReason is the reason of that hold: the comment of the take back,
// as much of it as a hold takes.
func takeBackHoldReason(comment string) string {
	reason := []rune(strings.TrimSpace(comment))
	if len(reason) == 0 {
		return "A person took the start back."
	}
	return string(reason[:min(len(reason), maxTakeBackHold)])
}

// maxTakeBackHold is how much of the comment of a take back becomes the reason
// of the hold: the longest reason of a hold.
const maxTakeBackHold = 500

// wayBackRound covers a round of opinions: it is canceled while it runs.
func (g *Gate) wayBackRound(ctx context.Context, q *sqlcgen.Queries, l sqlcgen.OrchestratorLog) (back, error) {
	v, err := decode[roundResult](l.Result)
	if err != nil {
		return back{}, err
	}
	round, err := q.GetOpinionRound(ctx, v.RoundID)
	if db.IsNoRows(err) {
		return none(gen.TakeBackNoWayBack), nil
	}
	if err != nil {
		return back{}, fmt.Errorf("get the round: %w", err)
	}
	if round.State != string(gen.OpinionRoundStateRunning) {
		return none(gen.TakeBackRoundFinished), nil
	}
	return back{apply: func(ctx context.Context, tx *engine.Tx, _ sqlcgen.OrchestratorLog, _ takeBackRequest) (map[string]any, error) {
		// The state is checked again under the lock of the round: its last run
		// may have ended meanwhile.
		err := g.svc.CancelOpinionRound(ctx, tx, v.RoundID)
		if errors.Is(err, engine.ErrRoundNotRunning) {
			return nil, refusedBack(gen.TakeBackRoundFinished)
		}
		return nil, err
	}}, nil
}

// refusedBack says why an entry cannot be taken back.
func refusedBack(reason gen.OrchestratorTakeBackReason) error {
	e := problem.InvalidState(string(reason))
	e.Title = "The action cannot be taken back"
	return e
}

// wayBackAnswer covers an approved plan, answered questions and a task that a
// rejection at triage canceled.
func (g *Gate) wayBackAnswer(ctx context.Context, q *sqlcgen.Queries, l sqlcgen.OrchestratorLog) (back, error) {
	before, err := decode[waitValue](l.Before)
	if err != nil {
		return back{}, err
	}
	after, err := decode[answerResult](l.Result)
	if err != nil {
		return back{}, err
	}
	key := gen.OrchestratorKey(l.Key)
	switch {
	case key == gen.KeyTriage && after.Outcome == "reject" && after.State == gen.TaskState(engine.StateCanceled):
		return back{apply: restoreCanceled}, nil
	case key == gen.KeyPlan && after.Outcome == "approve", key == gen.KeyAnswers:
	default:
		return none(gen.TakeBackNoWayBack), nil
	}
	if l.TaskID == nil {
		return none(gen.TakeBackNoWayBack), nil
	}
	row, err := q.GetTask(ctx, *l.TaskID)
	if err != nil {
		return back{}, fmt.Errorf("get task: %w", err)
	}
	switch row.State {
	case engine.StateDone, engine.StateCanceled:
		return none(gen.TakeBackTaskFinished), nil
	case engine.StateBacklog, engine.StateNew:
		return none(gen.TakeBackTaskInBacklog), nil
	}
	since := l.CreatedAt
	if l.DecidedAt != nil {
		since = *l.DecidedAt
	}
	merged, err := q.MergedSince(ctx, sqlcgen.MergedSinceParams{TaskID: row.ID, Since: since})
	if err != nil {
		return back{}, fmt.Errorf("look for a merge: %w", err)
	}
	if merged {
		return none(gen.TakeBackMerged), nil
	}
	project, err := q.GetProject(ctx, row.ProjectID)
	if err != nil {
		return back{}, fmt.Errorf("load project: %w", err)
	}
	version, err := workflow.OfTask(ctx, q, row.WorkflowRevisionID, row.WorkflowID, project.WorkflowID)
	if err != nil {
		return back{}, err
	}
	if !slices.ContainsFunc(version.Steps, func(s gen.Step) bool { return s.Key == before.Target && s.Type == gen.StepTypeAgent }) {
		return none(gen.TakeBackStepNotAgent), nil
	}
	return back{comment: true, apply: func(ctx context.Context, tx *engine.Tx, _ sqlcgen.OrchestratorLog, req takeBackRequest) (map[string]any, error) {
		_, err := tx.Transition(ctx, row.ID, engine.Command{
			Kind: engine.CmdTakeBack, StepKey: before.Target, Comment: req.comment, UserID: &req.person,
		})
		return nil, err
	}}, nil
}

func wayBackCreated(ctx context.Context, q *sqlcgen.Queries, l sqlcgen.OrchestratorLog) (back, error) {
	if l.TaskID == nil {
		return none(gen.TakeBackNoWayBack), nil
	}
	row, err := q.GetTask(ctx, *l.TaskID)
	if err != nil {
		return back{}, fmt.Errorf("get task: %w", err)
	}
	if finished(row.State) {
		return none(gen.TakeBackTaskFinished), nil
	}
	started, err := q.TaskHasRuns(ctx, &row.ID)
	if err != nil {
		return back{}, fmt.Errorf("look for runs: %w", err)
	}
	return back{confirm: started, apply: cancelCreated}, nil
}

func cancelCreated(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, req takeBackRequest) (map[string]any, error) {
	row, err := lockTask(ctx, tx.Queries(), l.TaskID)
	if err != nil {
		return nil, err
	}
	// The runs are read again under the lock: one may have started meanwhile.
	started, err := tx.Queries().TaskHasRuns(ctx, &row.ID)
	if err != nil {
		return nil, fmt.Errorf("look for runs: %w", err)
	}
	if started && !req.confirm {
		return nil, problem.Invalid(problem.Field("confirm", gen.Required))
	}
	prepare, err := task.PrepareCancel(nil)
	if err != nil {
		return nil, err
	}
	_, err = task.Act(ctx, tx, engine.Person(&req.person), row.ID, prepare)
	return nil, err
}

// restoreCanceled creates a canceled task anew in the backlog and links both.
func restoreCanceled(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, req takeBackRequest) (map[string]any, error) {
	q := tx.Queries()
	old, err := lockTask(ctx, q, l.TaskID)
	if err != nil {
		return nil, err
	}
	if old.State != engine.StateCanceled {
		return nil, errChanged
	}
	state := gen.TaskCreateStateBacklog
	priority := gen.Priority(old.Priority)
	ask := gen.AskLevel(old.AskLevel)
	row, err := task.Create(ctx, tx, engine.Person(&req.person), gen.TaskCreate{
		ProjectId: old.ProjectID, Title: old.Title, Description: &old.Description, Priority: &priority, AskLevel: &ask,
		TargetRelease: old.TargetRelease, State: &state, WorkflowId: old.WorkflowID,
	})
	if err != nil {
		return nil, err
	}
	if err := q.LinkRestoredTask(ctx, sqlcgen.LinkRestoredTaskParams{
		ID: row.ID, ParentTaskID: &old.ID, LimitCostMicros: old.LimitCostMicros, LimitRuns: old.LimitRuns, LimitRunSeconds: old.LimitRunSeconds, LimitTokens: old.LimitTokens,
	}); err != nil {
		return nil, fmt.Errorf("link the new task: %w", err)
	}
	notes := []struct {
		task uuid.UUID
		code string
		body string
		pid  uuid.UUID
	}{
		{old.ID, engine.CodeRestoredAs, fmt.Sprintf("#%d", row.Number), old.ProjectID},
		{row.ID, engine.CodeRestoredFrom, fmt.Sprintf("#%d", old.Number), row.ProjectID},
	}
	for _, n := range notes {
		if err := tx.SystemComment(ctx, n.task, n.pid, n.code, n.body); err != nil {
			return nil, err
		}
	}
	return map[string]any{"new_task_id": row.ID, "new_task_number": row.Number}, nil
}

func wayBackUpdate(ctx context.Context, q *sqlcgen.Queries, l sqlcgen.OrchestratorLog) (back, error) {
	if l.TaskID == nil {
		return none(gen.TakeBackNoWayBack), nil
	}
	row, err := q.GetTask(ctx, *l.TaskID)
	if err != nil {
		return back{}, fmt.Errorf("get task: %w", err)
	}
	if finished(row.State) {
		return none(gen.TakeBackTaskFinished), nil
	}
	return back{apply: restoreFields}, nil
}

func updateOf(v fieldValues) gen.TaskUpdate {
	return gen.TaskUpdate{Title: v.Title, Description: v.Description, Priority: v.Priority, BlockedBy: v.BlockedBy, Limits: v.Limits}
}

func restoreFields(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, req takeBackRequest) (map[string]any, error) {
	before, err := decode[fieldValues](l.Before)
	if err != nil {
		return nil, err
	}
	after, err := decode[fieldValues](l.Result)
	if err != nil {
		return nil, err
	}
	row, err := lockTask(ctx, tx.Queries(), l.TaskID)
	if err != nil {
		return nil, err
	}
	current, err := valuesOf(ctx, tx.Queries(), row, updateOf(after))
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(current, after) {
		return nil, errChanged
	}
	_, err = task.Update(ctx, tx, engine.Person(&req.person), row.ID, updateOf(before))
	return nil, err
}

func restoreReleases(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, r takeBackRequest) (map[string]any, error) {
	before, err := decode[releaseValues](l.Before)
	if err != nil {
		return nil, err
	}
	after, err := decode[releaseValues](l.Result)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(after.Tasks))
	for _, t := range after.Tasks {
		ids = append(ids, t.ID)
	}
	q := tx.Queries()
	if _, err := q.LockTasksForRelease(ctx, ids); err != nil {
		return nil, fmt.Errorf("lock tasks: %w", err)
	}
	current, err := releasesOf(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(current, after) {
		return nil, errChanged
	}
	for _, t := range before.Tasks {
		if _, err := task.SetRelease(ctx, tx, engine.Person(&r.person), []uuid.UUID{t.ID}, t.TargetRelease, nil); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// restoreBudgets puts back the budgets the action changed. The others stay as
// they are now.
func restoreBudgets(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, _ takeBackRequest) (map[string]any, error) {
	before, err := decode[budgetValues](l.Before)
	if err != nil {
		return nil, err
	}
	after, err := decode[budgetValues](l.Result)
	if err != nil {
		return nil, err
	}
	current, err := lockBudgets(ctx, tx.Queries())
	if err != nil {
		return nil, err
	}
	next := current.Budgets
	for _, old := range before.Budgets {
		was, is := budgetOf(after.Budgets, old.Account), budgetOf(current.Budgets, old.Account)
		if was != nil && reflect.DeepEqual(*was, old) {
			continue // The action left it.
		}
		if !reflect.DeepEqual(was, is) {
			return nil, errChanged
		}
		// A removed budget does not return under a name that no account has
		// any more, after a rename for example.
		if is == nil {
			if _, err := tx.Queries().GetProviderAccount(ctx, old.Account); db.IsNoRows(err) {
				return nil, errChanged
			} else if err != nil {
				return nil, fmt.Errorf("get provider account: %w", err)
			}
		}
		next = slices.DeleteFunc(slices.Clone(next), func(b gen.BudgetUpdate) bool { return b.Account == old.Account })
		next = append(next, old)
	}
	return nil, replaceBudgets(ctx, tx.Queries(), next)
}

// restoreSteps puts back the time limits and accounts the action changed.
func (g *Gate) restoreSteps(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, _ takeBackRequest) (map[string]any, error) {
	before, err := decode[stepValues](l.Before)
	if err != nil {
		return nil, err
	}
	after, err := decode[stepValues](l.Result)
	if err != nil {
		return nil, err
	}
	if l.WorkflowID == nil {
		return nil, errChanged
	}
	id := *l.WorkflowID
	current, err := g.lockWorkflow(ctx, tx.Queries(), id)
	if err != nil {
		return nil, err
	}
	steps := slices.Clone(current.Steps)
	for i, was := range after.Steps {
		j := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == was.Key })
		if j < 0 || !reflect.DeepEqual(stepValueOf(steps[j]), was) {
			return nil, errChanged
		}
		steps[j] = withStepValue(steps[j], before.Steps[i])
	}
	if _, err := g.workflows.ReplaceIn(ctx, tx.Queries(), id, gen.WorkflowReplace{
		Name: current.Name, Rules: &current.Rules, Steps: steps, Version: current.Version,
	}); err != nil {
		return nil, err
	}
	tx.After(func(ctx context.Context) { g.workflows.Replaced(ctx, id) })
	return nil, nil
}

// restoreWorkflow puts the workflow of before back, while the project still has
// the one of the action and the old one exists.
func (g *Gate) restoreWorkflow(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, _ takeBackRequest) (map[string]any, error) {
	before, err := decode[workflowValue](l.Before)
	if err != nil {
		return nil, err
	}
	after, err := decode[workflowValue](l.Result)
	if err != nil {
		return nil, err
	}
	row, err := lockProject(ctx, tx.Queries(), l.ProjectID)
	if err != nil {
		return nil, err
	}
	if row.WorkflowID != after.WorkflowID {
		return nil, errChanged
	}
	if _, err := tx.Queries().GetWorkflowForShare(ctx, before.WorkflowID); db.IsNoRows(err) {
		return nil, errChanged
	} else if err != nil {
		return nil, fmt.Errorf("get workflow: %w", err)
	}
	_, err = g.updateProject(ctx, tx, row.ID, gen.ProjectUpdate{WorkflowId: &before.WorkflowID})
	return nil, err
}

// restoreGroup puts the project back into the group of before, or out of every
// group.
func (g *Gate) restoreGroup(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, _ takeBackRequest) (map[string]any, error) {
	before, err := decode[groupValue](l.Before)
	if err != nil {
		return nil, err
	}
	after, err := decode[groupValue](l.Result)
	if err != nil {
		return nil, err
	}
	current, err := groupOf(ctx, tx.Queries(), l.ProjectID)
	if err != nil {
		return nil, err
	}
	if !sameID(current.PriorityGroupID, after.PriorityGroupID) {
		return nil, errChanged
	}
	if before.PriorityGroupID != nil {
		if _, err := tx.Queries().GetPriorityGroup(ctx, *before.PriorityGroupID); db.IsNoRows(err) {
			return nil, errChanged
		} else if err != nil {
			return nil, fmt.Errorf("get priority group: %w", err)
		}
	}
	_, err = g.setPriorityGroup(ctx, tx, *l.ProjectID, before.PriorityGroupID)
	return nil, err
}

func (g *Gate) wayBackRunner(ctx context.Context, q *sqlcgen.Queries, l sqlcgen.OrchestratorLog) (back, error) {
	if l.RunnerID == nil {
		return none(gen.TakeBackNoWayBack), nil
	}
	if _, err := q.GetRunner(ctx, *l.RunnerID); db.IsNoRows(err) {
		return none(gen.TakeBackNoWayBack), nil
	} else if err != nil {
		return back{}, fmt.Errorf("get runner: %w", err)
	}
	return back{apply: g.restoreRunner}, nil
}

// restoreRunner puts back what the action changed of a runner, while each of
// those values is still the one it set.
func (g *Gate) restoreRunner(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, _ takeBackRequest) (map[string]any, error) {
	before, err := decode[runnerChange](l.Before)
	if err != nil {
		return nil, err
	}
	after, err := decode[runnerChange](l.Result)
	if err != nil {
		return nil, err
	}
	r, err := lockRunner(ctx, tx.Queries(), l.RunnerID)
	if err != nil {
		return nil, err
	}
	current, ok := r.now(after)
	if !ok || !reflect.DeepEqual(current, after) {
		return nil, errChanged
	}
	if err := checkHostBusy(ctx, tx.Queries(), *l.RunnerID, before); err != nil {
		return nil, err
	}
	return nil, g.changeRunner(ctx, tx, *l.RunnerID, before)
}

// TakeBack undoes a performed action for a person.
func (g *Gate) TakeBack(ctx context.Context, id, person uuid.UUID, comment string, confirm bool) (gen.OrchestratorLogEntry, error) {
	var out gen.OrchestratorLogEntry
	err := g.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		l, err := lockEntry(ctx, q, id)
		if err != nil {
			return err
		}
		b, err := g.wayBack(ctx, q, l)
		if err != nil {
			return err
		}
		if b.reason != "" {
			return refusedBack(b.reason)
		}
		req := takeBackRequest{person: person, comment: comment, confirm: confirm}
		if b.comment && req.comment == "" {
			return problem.Invalid(problem.Field("comment", gen.Required))
		}
		if b.confirm && !req.confirm {
			return problem.Invalid(problem.Field("confirm", gen.Required))
		}
		extra, err := b.apply(ctx, tx, l, req)
		if err != nil {
			return err
		}
		p := sqlcgen.SetOrchestratorEntryStateParams{ID: id, State: string(gen.EntryTakenBack), DecidedBy: &person}
		if comment != "" {
			p.Comment = &comment
		}
		if extra != nil {
			result, err := decode[map[string]any](l.Result)
			if err != nil {
				return err
			}
			if result == nil {
				result = map[string]any{}
			}
			for k, v := range extra {
				result[k] = v
			}
			if p.Result, err = jsonOf(result); err != nil {
				return err
			}
		}
		if err := setState(ctx, tx, p); err != nil {
			return err
		}
		detail := "A person took the action " + l.Operation + " back."
		if comment != "" {
			detail += " Comment: " + comment
		}
		if err := wakeDecided(ctx, tx, id, l.TaskID, detail); err != nil {
			return err
		}
		out, err = g.read(ctx, q, id)
		return err
	})
	return out, err
}

// entryOf converts a row of the log with its way back.
func (g *Gate) entryOf(ctx context.Context, q *sqlcgen.Queries, r sqlcgen.GetOrchestratorEntryRow) (gen.OrchestratorLogEntry, error) {
	l := r.OrchestratorLog
	out := gen.OrchestratorLogEntry{
		Id: l.ID, Source: gen.OrchestratorLogEntrySource(l.Source), Key: gen.OrchestratorKey(l.Key), Operation: l.Operation,
		WorkflowId: l.WorkflowID, RunId: l.RunID, ProjectId: l.ProjectID, RunnerId: l.RunnerID, Reason: l.Reason, State: gen.OrchestratorEntryState(l.State),
		Detail: l.Detail, DecidedAt: l.DecidedAt, Comment: l.Comment, CreatedAt: l.CreatedAt,
	}
	// A list, like the budgets, is kept under its name.
	if l.Operation == opReplaceBudgets {
		var list []any
		if err := json.Unmarshal(l.Request, &list); err != nil {
			return out, fmt.Errorf("read the log entry: %w", err)
		}
		out.Request = map[string]any{"budgets": list}
	} else {
		request, err := decode[map[string]any](l.Request)
		if err != nil {
			return out, err
		}
		if request == nil {
			request = map[string]any{}
		}
		out.Request = request
	}
	for _, v := range []struct {
		raw []byte
		to  **map[string]any
	}{{l.Before, &out.Before}, {l.Result, &out.Result}} {
		if len(v.raw) == 0 {
			continue
		}
		m, err := decode[map[string]any](v.raw)
		if err != nil {
			return out, err
		}
		if m != nil {
			*v.to = &m
		}
	}
	if l.TaskID != nil && r.TaskNumber != nil {
		out.Task = &gen.OrchestratorTaskRef{Id: *l.TaskID, Number: int(*r.TaskNumber), ProjectId: *r.TaskProjectID, Title: *r.TaskTitle}
	}
	if l.DecidedBy != nil && r.DeciderLogin != nil {
		u := gen.User{Id: *l.DecidedBy, GithubLogin: *r.DeciderLogin, Name: r.DeciderName}
		if r.DeciderAvatarUrl != nil {
			u.AvatarUrl = *r.DeciderAvatarUrl
		}
		out.DecidedBy = &u
	}
	names, err := namesOf(ctx, q, out)
	if err != nil {
		return out, err
	}
	out.Names = names
	b, err := g.wayBack(ctx, q, l)
	if err != nil {
		return out, err
	}
	out.TakeBack = b.api()
	return out, nil
}

func (g *Gate) read(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (gen.OrchestratorLogEntry, error) {
	row, err := q.GetOrchestratorEntry(ctx, id)
	if db.IsNoRows(err) {
		return gen.OrchestratorLogEntry{}, &problem.Error{Code: gen.NotFound, Status: http.StatusNotFound, Title: "The resource does not exist"}
	}
	if err != nil {
		return gen.OrchestratorLogEntry{}, fmt.Errorf("read the log entry: %w", err)
	}
	return g.entryOf(ctx, q, row)
}
