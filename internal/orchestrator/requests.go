// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

func budgetError(err error) error {
	if errors.Is(err, usagestore.ErrInvalid) {
		return problem.Invalid(problem.FieldWithDetail("body", gen.InvalidFormat, err.Error()))
	}
	return err
}

// Handle performs the writing request of an external session: the request
// object of the generated server, with the reason and the message of the
// headers. A request the table does not name is refused and writes no entry.
func (g *Gate) Handle(ctx context.Context, request any, reason, message string) (status int, body any, err error) {
	a, ok := actionOf(request)
	if !ok {
		return 0, nil, closed("This route is closed to the orchestrator.")
	}
	a.Reason, a.Source = reason, gen.SourceExternal
	if message != "" {
		id, err := uuid.Parse(message)
		if err != nil {
			return 0, nil, errNotDelivered()
		}
		a.MessageID = &id
	}
	res, err := g.Perform(ctx, a)
	if err != nil {
		return 0, nil, err
	}
	return res.Status, res.Body, nil
}

// actionOf turns a request object into an action.
func actionOf(request any) (Action, bool) {
	switch r := request.(type) {
	case gen.CreateTaskRequestObject:
		return Action{Operation: opCreateTask, Body: deref(r.Body)}, true
	case gen.CreateCommentRequestObject:
		return Action{Operation: opCreateComment, TaskID: &r.TaskId, Body: deref(r.Body)}, true
	case gen.UpdateTaskRequestObject:
		return Action{Operation: opUpdateTask, TaskID: &r.TaskId, Body: deref(r.Body)}, true
	case gen.SetTargetReleaseRequestObject:
		return Action{Operation: opSetTargetRelease, Body: deref(r.Body)}, true
	case gen.RespondToTaskRequestObject:
		return Action{Operation: opRespondToTask, TaskID: &r.TaskId, Body: deref(r.Body)}, true
	case gen.PassOnTaskRequestObject:
		return Action{Operation: opPassOnTask, TaskID: &r.TaskId, Body: deref(r.Body)}, true
	case gen.HoldTaskRequestObject:
		return Action{Operation: opHoldTask, TaskID: &r.TaskId, Body: deref(r.Body)}, true
	case gen.EndTaskHoldRequestObject:
		return Action{Operation: opEndTaskHold, TaskID: &r.TaskId}, true
	case gen.SetTaskLevelRequestObject:
		return Action{Operation: opSetTaskLevel, TaskID: &r.TaskId, Body: deref(r.Body)}, true
	case gen.CancelTaskRequestObject:
		return Action{Operation: opCancelTask, TaskID: &r.TaskId, Body: deref(r.Body)}, true
	case gen.RetryTaskRequestObject:
		return Action{Operation: opRetryTask, TaskID: &r.TaskId}, true
	case gen.MoveTaskRequestObject:
		return Action{Operation: opMoveTask, TaskID: &r.TaskId, Body: deref(r.Body)}, true
	case gen.RebindTaskRequestObject:
		return Action{Operation: opRebindTask, TaskID: &r.TaskId, Body: deref(r.Body)}, true
	case gen.StartTaskAnywayRequestObject:
		return Action{Operation: opStartTaskAnyway, TaskID: &r.TaskId}, true
	case gen.DeferTaskRequestObject:
		return Action{Operation: opDeferTask, TaskID: &r.TaskId}, true
	case gen.ActivateTaskRequestObject:
		return Action{Operation: opActivateTask, TaskID: &r.TaskId}, true
	case gen.StopRunRequestObject:
		return Action{Operation: opStopRun, RunID: &r.RunId}, true
	case gen.UpdateProjectRequestObject:
		return Action{Operation: opUpdateProject, ProjectID: &r.ProjectId, Body: deref(r.Body)}, true
	case gen.SetProjectPriorityGroupRequestObject:
		return Action{Operation: opSetPriorityGroup, ProjectID: &r.ProjectId, Body: deref(r.Body)}, true
	case gen.ReplaceRunnerRequestObject:
		return Action{Operation: opReplaceRunner, RunnerID: &r.RunnerId, Body: deref(r.Body)}, true
	case gen.ReplaceWorkflowRequestObject:
		return Action{Operation: opReplaceWorkflow, WorkflowID: &r.WorkflowId, Body: deref(r.Body)}, true
	case gen.RequestTaskOpinionsRequestObject:
		return Action{Operation: opRequestOpinions, TaskID: &r.TaskId, Body: deref(r.Body)}, true
	case gen.ReplaceBudgetsRequestObject:
		return Action{Operation: opReplaceBudgets, Body: deref(r.Body)}, true
	case gen.CreateOrchestratorRuleRequestObject:
		return Action{Operation: opCreateRule, Body: deref(r.Body)}, true
	case gen.UpdateOrchestratorRuleRequestObject:
		return Action{Operation: opUpdateRule, RuleID: &r.RuleId, Body: deref(r.Body)}, true
	}
	return Action{}, false
}

// deref returns the body, or nil without one.
func deref[T any](v *T) any {
	if v == nil {
		return nil
	}
	return *v
}
