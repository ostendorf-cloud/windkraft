// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Server implements the operations of the contract. Every operation answers
// 501 until a step replaces it: define the method on Server and delete the
// line below it in unimplemented.go. The compiler keeps Server complete.
type Server struct {
	unimplemented
}

var _ gen.StrictServerInterface = (*Server)(nil)

// unimplemented answers every operation of the contract with ErrNotImplemented.
// Server embeds it, so a method on Server hides the one here.
type unimplemented struct{}

func (unimplemented) ListAgentProfiles(context.Context, gen.ListAgentProfilesRequestObject) (gen.ListAgentProfilesResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateAgentProfile(context.Context, gen.CreateAgentProfileRequestObject) (gen.CreateAgentProfileResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetAgentProfile(context.Context, gen.GetAgentProfileRequestObject) (gen.GetAgentProfileResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ReplaceAgentProfile(context.Context, gen.ReplaceAgentProfileRequestObject) (gen.ReplaceAgentProfileResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) FinishGithubLogin(context.Context, gen.FinishGithubLoginRequestObject) (gen.FinishGithubLoginResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) StartGithubLogin(context.Context, gen.StartGithubLoginRequestObject) (gen.StartGithubLoginResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) Logout(context.Context, gen.LogoutRequestObject) (gen.LogoutResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListInbox(context.Context, gen.ListInboxRequestObject) (gen.ListInboxResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetMe(context.Context, gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListProjects(context.Context, gen.ListProjectsRequestObject) (gen.ListProjectsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateProject(context.Context, gen.CreateProjectRequestObject) (gen.CreateProjectResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetProject(context.Context, gen.GetProjectRequestObject) (gen.GetProjectResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) UpdateProject(context.Context, gen.UpdateProjectRequestObject) (gen.UpdateProjectResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetProjectBoard(context.Context, gen.GetProjectBoardRequestObject) (gen.GetProjectBoardResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetPushConfig(context.Context, gen.GetPushConfigRequestObject) (gen.GetPushConfigResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreatePushSubscription(context.Context, gen.CreatePushSubscriptionRequestObject) (gen.CreatePushSubscriptionResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeletePushSubscription(context.Context, gen.DeletePushSubscriptionRequestObject) (gen.DeletePushSubscriptionResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListRunners(context.Context, gen.ListRunnersRequestObject) (gen.ListRunnersResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateRunner(context.Context, gen.CreateRunnerRequestObject) (gen.CreateRunnerResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetRunner(context.Context, gen.GetRunnerRequestObject) (gen.GetRunnerResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ReplaceRunner(context.Context, gen.ReplaceRunnerRequestObject) (gen.ReplaceRunnerResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) RotateRunnerToken(context.Context, gen.RotateRunnerTokenRequestObject) (gen.RotateRunnerTokenResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetRunRecording(context.Context, gen.GetRunRecordingRequestObject) (gen.GetRunRecordingResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) StopRun(context.Context, gen.StopRunRequestObject) (gen.StopRunResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetScheduler(context.Context, gen.GetSchedulerRequestObject) (gen.GetSchedulerResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) UpdateScheduler(context.Context, gen.UpdateSchedulerRequestObject) (gen.UpdateSchedulerResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListSessions(context.Context, gen.ListSessionsRequestObject) (gen.ListSessionsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetSession(context.Context, gen.GetSessionRequestObject) (gen.GetSessionResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListTasks(context.Context, gen.ListTasksRequestObject) (gen.ListTasksResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateTask(context.Context, gen.CreateTaskRequestObject) (gen.CreateTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetTask(context.Context, gen.GetTaskRequestObject) (gen.GetTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) UpdateTask(context.Context, gen.UpdateTaskRequestObject) (gen.UpdateTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ActivateTask(context.Context, gen.ActivateTaskRequestObject) (gen.ActivateTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetSettings(context.Context, gen.GetSettingsRequestObject) (gen.GetSettingsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ReplaceSettings(context.Context, gen.ReplaceSettingsRequestObject) (gen.ReplaceSettingsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CancelTask(context.Context, gen.CancelTaskRequestObject) (gen.CancelTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListComments(context.Context, gen.ListCommentsRequestObject) (gen.ListCommentsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateComment(context.Context, gen.CreateCommentRequestObject) (gen.CreateCommentResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeferTask(context.Context, gen.DeferTaskRequestObject) (gen.DeferTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) MoveTask(context.Context, gen.MoveTaskRequestObject) (gen.MoveTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) RebindTask(context.Context, gen.RebindTaskRequestObject) (gen.RebindTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) RespondToTask(context.Context, gen.RespondToTaskRequestObject) (gen.RespondToTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) RetryTask(context.Context, gen.RetryTaskRequestObject) (gen.RetryTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListWorkflows(context.Context, gen.ListWorkflowsRequestObject) (gen.ListWorkflowsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateWorkflow(context.Context, gen.CreateWorkflowRequestObject) (gen.CreateWorkflowResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ImportWorkflow(context.Context, gen.ImportWorkflowRequestObject) (gen.ImportWorkflowResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetWorkflow(context.Context, gen.GetWorkflowRequestObject) (gen.GetWorkflowResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ReplaceWorkflow(context.Context, gen.ReplaceWorkflowRequestObject) (gen.ReplaceWorkflowResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ExportWorkflow(context.Context, gen.ExportWorkflowRequestObject) (gen.ExportWorkflowResponseObject, error) {
	return nil, ErrNotImplemented
}
