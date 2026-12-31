// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/config"
)

// Server implements the operations of the contract that no domain handler
// takes over. Every one of them answers 501 until a step replaces it. API
// embeds Server below the handlers of the domains, so a method of a domain
// hides the stub of its operation. The compiler keeps Server complete.
type Server struct {
	unimplemented

	// Auth answers the sign-in operations. Without it they answer 501.
	Auth *auth.Service
	// Instance holds the label of this installation. It may be empty.
	Instance      config.Instance
	ServerVersion string
}

var _ gen.StrictServerInterface = (*Server)(nil)

// unimplemented answers every operation of the contract with ErrNotImplemented.
// Server embeds it, so a method on Server hides the one here.
type unimplemented struct{}

func (unimplemented) GetInstance(context.Context, gen.GetInstanceRequestObject) (gen.GetInstanceResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListRunBlockers(context.Context, gen.ListRunBlockersRequestObject) (gen.ListRunBlockersResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListProviderAccounts(context.Context, gen.ListProviderAccountsRequestObject) (gen.ListProviderAccountsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateProviderAccount(context.Context, gen.CreateProviderAccountRequestObject) (gen.CreateProviderAccountResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) UpdateProviderAccount(context.Context, gen.UpdateProviderAccountRequestObject) (gen.UpdateProviderAccountResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeleteProviderAccount(context.Context, gen.DeleteProviderAccountRequestObject) (gen.DeleteProviderAccountResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) AttachProviderAccount(context.Context, gen.AttachProviderAccountRequestObject) (gen.AttachProviderAccountResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DetachProviderAccount(context.Context, gen.DetachProviderAccountRequestObject) (gen.DetachProviderAccountResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListInboxDone(context.Context, gen.ListInboxDoneRequestObject) (gen.ListInboxDoneResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) AcknowledgeAllInboxDone(context.Context, gen.AcknowledgeAllInboxDoneRequestObject) (gen.AcknowledgeAllInboxDoneResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) AcknowledgeTask(context.Context, gen.AcknowledgeTaskRequestObject) (gen.AcknowledgeTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetUsage(context.Context, gen.GetUsageRequestObject) (gen.GetUsageResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetUsageSeries(context.Context, gen.GetUsageSeriesRequestObject) (gen.GetUsageSeriesResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetUsageSummary(context.Context, gen.GetUsageSummaryRequestObject) (gen.GetUsageSummaryResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListUsageReviews(context.Context, gen.ListUsageReviewsRequestObject) (gen.ListUsageReviewsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) RequestUsageReview(context.Context, gen.RequestUsageReviewRequestObject) (gen.RequestUsageReviewResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetUsageReview(context.Context, gen.GetUsageReviewRequestObject) (gen.GetUsageReviewResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateUsageReviewTask(context.Context, gen.CreateUsageReviewTaskRequestObject) (gen.CreateUsageReviewTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetActivityToday(context.Context, gen.GetActivityTodayRequestObject) (gen.GetActivityTodayResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetTaskActivity(context.Context, gen.GetTaskActivityRequestObject) (gen.GetTaskActivityResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetResourceActivity(context.Context, gen.GetResourceActivityRequestObject) (gen.GetResourceActivityResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetLimitActivity(context.Context, gen.GetLimitActivityRequestObject) (gen.GetLimitActivityResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetActivityReading(context.Context, gen.GetActivityReadingRequestObject) (gen.GetActivityReadingResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetOrchestratorActivity(context.Context, gen.GetOrchestratorActivityRequestObject) (gen.GetOrchestratorActivityResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetRunActivity(context.Context, gen.GetRunActivityRequestObject) (gen.GetRunActivityResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetRunEndings(context.Context, gen.GetRunEndingsRequestObject) (gen.GetRunEndingsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetRunStatistics(context.Context, gen.GetRunStatisticsRequestObject) (gen.GetRunStatisticsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListStatisticsTasks(context.Context, gen.ListStatisticsTasksRequestObject) (gen.ListStatisticsTasksResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetTaskRounds(context.Context, gen.GetTaskRoundsRequestObject) (gen.GetTaskRoundsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetTaskUsage(context.Context, gen.GetTaskUsageRequestObject) (gen.GetTaskUsageResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListTaskOpinions(context.Context, gen.ListTaskOpinionsRequestObject) (gen.ListTaskOpinionsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) RequestTaskOpinions(context.Context, gen.RequestTaskOpinionsRequestObject) (gen.RequestTaskOpinionsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListBudgets(context.Context, gen.ListBudgetsRequestObject) (gen.ListBudgetsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ReplaceBudgets(context.Context, gen.ReplaceBudgetsRequestObject) (gen.ReplaceBudgetsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CloseCaughtSecret(context.Context, gen.CloseCaughtSecretRequestObject) (gen.CloseCaughtSecretResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListInbox(context.Context, gen.ListInboxRequestObject) (gen.ListInboxResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListPriorityGroups(context.Context, gen.ListPriorityGroupsRequestObject) (gen.ListPriorityGroupsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreatePriorityGroup(context.Context, gen.CreatePriorityGroupRequestObject) (gen.CreatePriorityGroupResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) UpdatePriorityGroup(context.Context, gen.UpdatePriorityGroupRequestObject) (gen.UpdatePriorityGroupResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeletePriorityGroup(context.Context, gen.DeletePriorityGroupRequestObject) (gen.DeletePriorityGroupResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) SetProjectPriorityGroup(context.Context, gen.SetProjectPriorityGroupRequestObject) (gen.SetProjectPriorityGroupResponseObject, error) {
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

func (unimplemented) LiftMergeHold(context.Context, gen.LiftMergeHoldRequestObject) (gen.LiftMergeHoldResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetProjectBoard(context.Context, gen.GetProjectBoardRequestObject) (gen.GetProjectBoardResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListAllReleases(context.Context, gen.ListAllReleasesRequestObject) (gen.ListAllReleasesResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListReleases(context.Context, gen.ListReleasesRequestObject) (gen.ListReleasesResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetRelease(context.Context, gen.GetReleaseRequestObject) (gen.GetReleaseResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CheckRelease(context.Context, gen.CheckReleaseRequestObject) (gen.CheckReleaseResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) PublishRelease(context.Context, gen.PublishReleaseRequestObject) (gen.PublishReleaseResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) SetTargetRelease(context.Context, gen.SetTargetReleaseRequestObject) (gen.SetTargetReleaseResponseObject, error) {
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

func (unimplemented) GetRunnerMetrics(context.Context, gen.GetRunnerMetricsRequestObject) (gen.GetRunnerMetricsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetRunner(context.Context, gen.GetRunnerRequestObject) (gen.GetRunnerResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeleteRunner(context.Context, gen.DeleteRunnerRequestObject) (gen.DeleteRunnerResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ReplaceRunner(context.Context, gen.ReplaceRunnerRequestObject) (gen.ReplaceRunnerResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) RotateRunnerToken(context.Context, gen.RotateRunnerTokenRequestObject) (gen.RotateRunnerTokenResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CheckRunnerSignIn(context.Context, gen.CheckRunnerSignInRequestObject) (gen.CheckRunnerSignInResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) StartRunnerSignIn(context.Context, gen.StartRunnerSignInRequestObject) (gen.StartRunnerSignInResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetRunnerSignIn(context.Context, gen.GetRunnerSignInRequestObject) (gen.GetRunnerSignInResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CancelRunnerSignIn(context.Context, gen.CancelRunnerSignInRequestObject) (gen.CancelRunnerSignInResponseObject, error) {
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

func (unimplemented) ListSimilarTasks(context.Context, gen.ListSimilarTasksRequestObject) (gen.ListSimilarTasksResponseObject, error) {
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

func (unimplemented) ListDecisions(context.Context, gen.ListDecisionsRequestObject) (gen.ListDecisionsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetDecision(context.Context, gen.GetDecisionRequestObject) (gen.GetDecisionResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetProjectConcept(context.Context, gen.GetProjectConceptRequestObject) (gen.GetProjectConceptResponseObject, error) {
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

func (unimplemented) SetTaskLevel(context.Context, gen.SetTaskLevelRequestObject) (gen.SetTaskLevelResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) PassOnTask(context.Context, gen.PassOnTaskRequestObject) (gen.PassOnTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) HoldTask(context.Context, gen.HoldTaskRequestObject) (gen.HoldTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) EndTaskHold(context.Context, gen.EndTaskHoldRequestObject) (gen.EndTaskHoldResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ReopenTask(context.Context, gen.ReopenTaskRequestObject) (gen.ReopenTaskResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) StartTaskAnyway(context.Context, gen.StartTaskAnywayRequestObject) (gen.StartTaskAnywayResponseObject, error) {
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

func (unimplemented) CopyWorkflow(context.Context, gen.CopyWorkflowRequestObject) (gen.CopyWorkflowResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeleteWorkflow(context.Context, gen.DeleteWorkflowRequestObject) (gen.DeleteWorkflowResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CompareWorkflow(context.Context, gen.CompareWorkflowRequestObject) (gen.CompareWorkflowResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetWorkflowRevision(context.Context, gen.GetWorkflowRevisionRequestObject) (gen.GetWorkflowRevisionResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ExportWorkflow(context.Context, gen.ExportWorkflowRequestObject) (gen.ExportWorkflowResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetMyNotifications(context.Context, gen.GetMyNotificationsRequestObject) (gen.GetMyNotificationsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) PutMyNotifications(context.Context, gen.PutMyNotificationsRequestObject) (gen.PutMyNotificationsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetMyWebhook(context.Context, gen.GetMyWebhookRequestObject) (gen.GetMyWebhookResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) PutMyWebhook(context.Context, gen.PutMyWebhookRequestObject) (gen.PutMyWebhookResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeleteMyWebhook(context.Context, gen.DeleteMyWebhookRequestObject) (gen.DeleteMyWebhookResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) RotateMyWebhookSecret(context.Context, gen.RotateMyWebhookSecretRequestObject) (gen.RotateMyWebhookSecretResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListHosts(context.Context, gen.ListHostsRequestObject) (gen.ListHostsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateHost(context.Context, gen.CreateHostRequestObject) (gen.CreateHostResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetHost(context.Context, gen.GetHostRequestObject) (gen.GetHostResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ReplaceHost(context.Context, gen.ReplaceHostRequestObject) (gen.ReplaceHostResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeleteHost(context.Context, gen.DeleteHostRequestObject) (gen.DeleteHostResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) StartHostOperation(context.Context, gen.StartHostOperationRequestObject) (gen.StartHostOperationResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetHostOperation(context.Context, gen.GetHostOperationRequestObject) (gen.GetHostOperationResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetRunnerLogin(context.Context, gen.GetRunnerLoginRequestObject) (gen.GetRunnerLoginResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) UpdateRunnerLogin(context.Context, gen.UpdateRunnerLoginRequestObject) (gen.UpdateRunnerLoginResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeleteRunnerLogin(context.Context, gen.DeleteRunnerLoginRequestObject) (gen.DeleteRunnerLoginResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) AcceptIncomingItem(context.Context, gen.AcceptIncomingItemRequestObject) (gen.AcceptIncomingItemResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) IgnoreIncomingItem(context.Context, gen.IgnoreIncomingItemRequestObject) (gen.IgnoreIncomingItemResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListIncomingItems(context.Context, gen.ListIncomingItemsRequestObject) (gen.ListIncomingItemsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListSources(context.Context, gen.ListSourcesRequestObject) (gen.ListSourcesResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateSource(context.Context, gen.CreateSourceRequestObject) (gen.CreateSourceResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetSource(context.Context, gen.GetSourceRequestObject) (gen.GetSourceResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) UpdateSource(context.Context, gen.UpdateSourceRequestObject) (gen.UpdateSourceResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeleteSource(context.Context, gen.DeleteSourceRequestObject) (gen.DeleteSourceResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateHostCommand(context.Context, gen.CreateHostCommandRequestObject) (gen.CreateHostCommandResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetHostInstallScript(context.Context, gen.GetHostInstallScriptRequestObject) (gen.GetHostInstallScriptResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) EnrollHost(context.Context, gen.EnrollHostRequestObject) (gen.EnrollHostResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) AcceptOrchestratorProposal(context.Context, gen.AcceptOrchestratorProposalRequestObject) (gen.AcceptOrchestratorProposalResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeclineOrchestratorProposal(context.Context, gen.DeclineOrchestratorProposalRequestObject) (gen.DeclineOrchestratorProposalResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) TakeBackOrchestratorAction(context.Context, gen.TakeBackOrchestratorActionRequestObject) (gen.TakeBackOrchestratorActionResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetOrchestrator(context.Context, gen.GetOrchestratorRequestObject) (gen.GetOrchestratorResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) UpdateOrchestrator(context.Context, gen.UpdateOrchestratorRequestObject) (gen.UpdateOrchestratorResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateOrchestratorToken(context.Context, gen.CreateOrchestratorTokenRequestObject) (gen.CreateOrchestratorTokenResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeleteOrchestratorToken(context.Context, gen.DeleteOrchestratorTokenRequestObject) (gen.DeleteOrchestratorTokenResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListOrchestratorLog(context.Context, gen.ListOrchestratorLogRequestObject) (gen.ListOrchestratorLogResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListOrchestratorMessages(context.Context, gen.ListOrchestratorMessagesRequestObject) (gen.ListOrchestratorMessagesResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) PostOrchestratorMessage(context.Context, gen.PostOrchestratorMessageRequestObject) (gen.PostOrchestratorMessageResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetOrchestratorMessage(context.Context, gen.GetOrchestratorMessageRequestObject) (gen.GetOrchestratorMessageResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) AnswerOrchestratorQuestion(context.Context, gen.AnswerOrchestratorQuestionRequestObject) (gen.AnswerOrchestratorQuestionResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListOrchestratorTurns(context.Context, gen.ListOrchestratorTurnsRequestObject) (gen.ListOrchestratorTurnsResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) RetryOrchestratorTurn(context.Context, gen.RetryOrchestratorTurnRequestObject) (gen.RetryOrchestratorTurnResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ListOrchestratorRules(context.Context, gen.ListOrchestratorRulesRequestObject) (gen.ListOrchestratorRulesResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CreateOrchestratorRule(context.Context, gen.CreateOrchestratorRuleRequestObject) (gen.CreateOrchestratorRuleResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ImportOrchestratorRules(context.Context, gen.ImportOrchestratorRulesRequestObject) (gen.ImportOrchestratorRulesResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) UpdateOrchestratorRule(context.Context, gen.UpdateOrchestratorRuleRequestObject) (gen.UpdateOrchestratorRuleResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DeleteOrchestratorRule(context.Context, gen.DeleteOrchestratorRuleRequestObject) (gen.DeleteOrchestratorRuleResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) TakeOrchestratorTurn(context.Context, gen.TakeOrchestratorTurnRequestObject) (gen.TakeOrchestratorTurnResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetOrchestratorBrief(context.Context, gen.GetOrchestratorBriefRequestObject) (gen.GetOrchestratorBriefResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) WriteOrchestratorMessage(context.Context, gen.WriteOrchestratorMessageRequestObject) (gen.WriteOrchestratorMessageResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) SaveOrchestratorNotes(context.Context, gen.SaveOrchestratorNotesRequestObject) (gen.SaveOrchestratorNotesResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) SetOrchestratorTime(context.Context, gen.SetOrchestratorTimeRequestObject) (gen.SetOrchestratorTimeResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) DropOrchestratorTime(context.Context, gen.DropOrchestratorTimeRequestObject) (gen.DropOrchestratorTimeResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) CloseOrchestratorQuestion(context.Context, gen.CloseOrchestratorQuestionRequestObject) (gen.CloseOrchestratorQuestionResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetExternalUsage(context.Context, gen.GetExternalUsageRequestObject) (gen.GetExternalUsageResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) ReportExternalUsage(context.Context, gen.ReportExternalUsageRequestObject) (gen.ReportExternalUsageResponseObject, error) {
	return nil, ErrNotImplemented
}

func (unimplemented) GetCurrentAPIToken(context.Context, gen.GetCurrentAPITokenRequestObject) (gen.GetCurrentAPITokenResponseObject, error) {
	return nil, ErrNotImplemented
}
