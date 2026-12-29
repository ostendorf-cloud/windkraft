// SPDX-License-Identifier: Elastic-2.0

// Package task serves the tasks, their comments, the inbox, the board and the
// scheduler. Every change of a task goes through package engine.
package task

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// reasonOf returns the attention reason the API shows: only in needs_attention.
func reasonOf(t sqlcgen.Task) *gen.AttentionReason {
	if t.State != engine.StateNeedsAttention || t.AttentionReason == nil {
		return nil
	}
	r := gen.AttentionReason(*t.AttentionReason)
	return &r
}

func stepStatusOf(s *string) *gen.StepStatus {
	if s == nil {
		return nil
	}
	v := gen.StepStatus(*s)
	return &v
}

func suggestionOf(s *string) *gen.SuggestionTarget {
	if s == nil {
		return nil
	}
	v := gen.SuggestionTarget(*s)
	return &v
}

func personReasonOf(r *string) *gen.PersonReason { return (*gen.PersonReason)(r) }

// levelOf is the level of the item of a task, nil while nothing waits.
func levelOf(audience *gen.AttentionAudience, level *string) *gen.NotificationLevel {
	if audience == nil {
		return nil
	}
	return (*gen.NotificationLevel)(level)
}

func audienceOf(state string, status *string, audience string) *gen.AttentionAudience {
	if state == engine.StateNeedsAttention || (state == engine.StateActive && status != nil && *status == engine.StatusWaitingForPerson) {
		a := gen.AttentionAudience(audience)
		return &a
	}
	return nil
}

// summary converts a task row to the short form.
func summary(t sqlcgen.Task) gen.TaskSummary {
	s := gen.TaskSummary{
		Id: t.ID, Number: int(t.Number), ProjectId: t.ProjectID, Title: t.Title,
		Priority: gen.Priority(t.Priority), State: gen.TaskState(t.State), StepKey: t.StepKey,
		StepStatus: stepStatusOf(t.StepStatus), CurrentRunId: t.CurrentRunID,
		SuggestionTarget: suggestionOf(t.SuggestionTarget), AttentionReason: reasonOf(t),
		AttentionAudience: audienceOf(t.State, t.StepStatus, t.AttentionAudience),
		RunnerId:          t.RunnerID, CreatedBy: gen.TaskCreator(t.CreatedBy), UpdatedAt: t.UpdatedAt,
		TargetRelease: t.TargetRelease, ReleasedIn: t.ReleasedIn,
	}
	if s.AttentionAudience != nil {
		s.PassedOnReason, s.PersonReason = t.PassedOnReason, personReasonOf(t.PersonReason)
		s.NoReactionSince = t.NoReactionSince
	}
	return s
}

// full converts a task row to the full form. pending is the open request, held
// says whether a dependency holds the task, paused whether a person may move it
// off its paused runner, kept is why the runner it stays with did not start its
// run, or nil.
func full(t sqlcgen.Task, pending *gen.HumanRequest, hold *gen.TaskHold, held, paused bool, kept *string) gen.Task {
	out := gen.Task{
		Id: t.ID, Number: int(t.Number), ProjectId: t.ProjectID, Title: t.Title, Description: t.Description, AskLevel: gen.AskLevel(t.AskLevel),
		Priority: gen.Priority(t.Priority), State: gen.TaskState(t.State), StepKey: t.StepKey,
		StepStatus: stepStatusOf(t.StepStatus), CurrentRunId: t.CurrentRunID,
		SuggestionTarget: suggestionOf(t.SuggestionTarget), AttentionReason: reasonOf(t), RunnerId: t.RunnerID,
		CreatedBy: gen.TaskCreator(t.CreatedBy), UpdatedAt: t.UpdatedAt, CreatedAt: t.CreatedAt,
		TargetRelease: t.TargetRelease, ReleasedIn: t.ReleasedIn,
		EntryStepKey: t.EntryStepKey, StepEnteredAt: t.StepEnteredAt, PullRequestUrl: t.PullRequestUrl,
		ParentTaskId: t.ParentTaskID, PendingRequest: pending, Branch: t.Branch, BranchPushed: t.BranchPushed,
		AttentionAudience:  audienceOf(t.State, t.StepStatus, t.AttentionAudience),
		RunnersNotReady:    []gen.TaskRunnerNotReady{},
		CancelReason:       (*gen.CancelReason)(t.CancelReason),
		Hold:               hold,
		KeptOnRunnerReason: kept,
		Actions: engine.Actions(engine.Task{
			State: t.State, StepStatus: t.StepStatus, Held: held, OnPausedRunner: paused, KeptOnRunner: kept != nil, OnHold: hold != nil,
			AttentionReason: t.AttentionReason, AttentionAudience: gen.AttentionAudience(t.AttentionAudience),
		}),
	}
	out.AttentionLevel = levelOf(out.AttentionAudience, t.AttentionLevel)
	if out.AttentionAudience != nil {
		out.PassedOnReason, out.PersonReason = t.PassedOnReason, personReasonOf(t.PersonReason)
		out.NoReactionSince = t.NoReactionSince
	}
	if t.State == engine.StateNeedsAttention {
		out.AttentionDetail = t.AttentionDetail
	}
	return out
}

// pendingRequest loads the open request of a task with its questions.
func pendingRequest(ctx context.Context, q *sqlcgen.Queries, t sqlcgen.Task) (*gen.HumanRequest, error) {
	if t.State != engine.StateActive {
		return nil, nil
	}
	req, err := q.GetOpenRequest(ctx, t.ID)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load request: %w", err)
	}
	out := &gen.HumanRequest{Id: req.ID, Kind: gen.HumanKind(req.Kind), Instruction: req.Instruction, Outcomes: req.Outcomes}
	rows, err := q.ListRequestQuestions(ctx, req.ID)
	if err != nil {
		return nil, fmt.Errorf("load questions: %w", err)
	}
	if len(rows) > 0 {
		questions := make([]gen.Question, 0, len(rows))
		for _, r := range rows {
			question, err := questionOf(r)
			if err != nil {
				return nil, err
			}
			questions = append(questions, question)
		}
		out.Questions = &questions
	}
	return out, nil
}

// questionOf builds the question of the API from a stored row. A text question
// carries no kind, options or recommended options, as an old one never did.
func questionOf(r sqlcgen.ListRequestQuestionsRow) (gen.Question, error) {
	out := gen.Question{Id: r.QuestionID, Title: r.Title, Body: r.Body, Recommended: r.Recommended}
	if r.Kind == string(gen.Text) {
		return out, nil
	}
	kind := gen.QuestionKind(r.Kind)
	out.Kind = &kind
	var options []gen.QuestionOption
	if err := json.Unmarshal(r.Options, &options); err != nil {
		return gen.Question{}, fmt.Errorf("read options: %w", err)
	}
	out.Options = &options
	if len(r.RecommendedOptions) > 0 {
		out.RecommendedOptions = &r.RecommendedOptions
	}
	return out, nil
}

// load returns one task in the full form.
func load(ctx context.Context, svc *engine.Service, q *sqlcgen.Queries, id uuid.UUID) (gen.Task, error) {
	t, err := q.GetTask(ctx, id)
	if err != nil {
		return gen.Task{}, err
	}
	pending, err := pendingRequest(ctx, q, t)
	if err != nil {
		return gen.Task{}, err
	}
	held, err := q.IsTaskHeld(ctx, t.ID)
	if err != nil {
		return gen.Task{}, fmt.Errorf("read whether the task is held: %w", err)
	}
	paused, err := q.TaskCanLeavePausedRunner(ctx, t.ID)
	if err != nil {
		return gen.Task{}, fmt.Errorf("read whether the task can leave a paused runner: %w", err)
	}
	holds, err := holdsOf(ctx, q, []uuid.UUID{t.ID})
	if err != nil {
		return gen.Task{}, err
	}
	var kept *string
	if reason, err := q.TaskKeptOnRunner(ctx, t.ID); err == nil {
		kept = &reason
	} else if !db.IsNoRows(err) {
		return gen.Task{}, fmt.Errorf("read whether the task is kept on its runner: %w", err)
	}
	out := full(t, pending, holds[t.ID], held, paused, kept)
	if u := svc.TaskURL(t.ID); u != "" {
		out.WebUrl = &u
	}
	if err := fillDependencies(ctx, q, &out); err != nil {
		return gen.Task{}, err
	}
	if err := fillReports(ctx, q, &out); err != nil {
		return gen.Task{}, err
	}
	walks, err := q.GetTaskWorkflow(ctx, t.ID)
	if err != nil {
		return gen.Task{}, fmt.Errorf("load the workflow of the task: %w", err)
	}
	out.WorkflowId, out.WorkflowRevision = walks.WorkflowID, int(walks.Number)
	out.DescriptionLocked = walks.DescriptionLocked
	if t.RunnerID != nil {
		name, err := q.GetRunnerName(ctx, *t.RunnerID)
		if err != nil {
			return gen.Task{}, fmt.Errorf("read the name of the runner: %w", err)
		}
		out.RunnerName = &name
	}
	if out.MergeHeldSince, err = engine.MergeHeldSince(ctx, q, t); err != nil {
		return gen.Task{}, err
	}
	if t.State == engine.StateActive {
		names, err := q.GetRepeatingChecks(ctx, t.ID)
		if err != nil && !db.IsNoRows(err) {
			return gen.Task{}, fmt.Errorf("load the repeated checks: %w", err)
		}
		if len(names) > 0 {
			out.RepeatingChecks = &names
		}
	}
	if out.WaitsForPausedRunner, err = q.TaskWaitsForPausedRunner(ctx, t.ID); err != nil {
		return gen.Task{}, fmt.Errorf("read whether the task waits for a paused runner: %w", err)
	}
	switch wait, err := q.TaskWait(ctx, t.ID); {
	case err == nil:
		if wait.Reason != "" {
			out.WaitingReason = &wait.Reason
		}
		out.WaitsWithUnpushedWork = wait.Unpushed
	case !db.IsNoRows(err):
		return gen.Task{}, fmt.Errorf("read why the task waits: %w", err)
	}
	waiting, err := q.ListNotReadyRunnersOfTask(ctx, t.ID)
	if err != nil {
		return gen.Task{}, fmt.Errorf("list runners that are not ready: %w", err)
	}
	for _, r := range waiting {
		if r.NotReadyCause == nil || r.NotReadyReason == nil || r.NotReadySince == nil {
			continue
		}
		out.RunnersNotReady = append(out.RunnersNotReady, gen.TaskRunnerNotReady{
			RunnerId: r.ID, Name: r.Name, Cause: gen.RunnerNotReadyCause(*r.NotReadyCause), Reason: *r.NotReadyReason, Since: *r.NotReadySince,
		})
	}
	if t.State == engine.StateActive && t.StepStatus != nil && *t.StepStatus == string(gen.StepStatusChecking) {
		until, err := q.GetCheckLimit(ctx, t.ID)
		if err != nil && !db.IsNoRows(err) {
			return gen.Task{}, fmt.Errorf("read the wait of the check: %w", err)
		}
		out.CheckLimitedUntil = until
	}
	settings, err := q.GetSettings(ctx)
	if err != nil {
		return gen.Task{}, fmt.Errorf("read settings: %w", err)
	}
	sums, err := q.TaskLimitSums(ctx, &t.ID)
	if err != nil {
		return gen.Task{}, fmt.Errorf("sum the usage: %w", err)
	}
	tokens, err := workflow.TaskAllowance(ctx, q, t, settings)
	if err != nil {
		return gen.Task{}, err
	}
	own := usagestore.Limits{Tokens: t.LimitTokens, CostMicros: t.LimitCostMicros, Runs: t.LimitRuns, RunSeconds: t.LimitRunSeconds}
	def := usagestore.Limits{Tokens: tokens, CostMicros: settings.TaskLimitCostMicros, Runs: settings.TaskLimitRuns, RunSeconds: settings.TaskLimitRunSeconds}
	limits := usagestore.LimitsToAPI(own)
	effective := usagestore.LimitsEffectiveToAPI(usagestore.Effective(own, def), usagestore.Used{Tokens: sums.Tokens, Runs: sums.Runs, CostMicros: sums.CostMicros, RunSeconds: sums.RunSeconds})
	out.Limits, out.LimitsEffective = &limits, &effective
	if err := fillHandover(ctx, q, t, &out); err != nil {
		return gen.Task{}, err
	}
	return out, nil
}

// fillHandover sets who is responsible for the task and where it stands.
func fillHandover(ctx context.Context, q *sqlcgen.Queries, t sqlcgen.Task, out *gen.Task) error {
	h := gen.TaskHandover{RunnerId: t.RunnerID, Lease: &t.Lease, PullRequestUrl: t.PullRequestUrl}
	// A run whose agent pushed by itself and failed may report a commit before
	// the branch counts as pushed: the two never contradict each other.
	if t.BranchPushed {
		h.PushedCommit = t.PushedCommit
	}
	last, err := q.LastFinishedRunOfTask(ctx, t.ID)
	switch {
	case db.IsNoRows(err):
	case err != nil:
		return fmt.Errorf("read the last finished run: %w", err)
	default:
		h.LastStep = &gen.TaskHandoverStep{Key: last.StepKey, Name: last.StepName, FinishedAt: last.EndedAt}
		h.Rules = &gen.TaskHandoverRules{WorkflowId: last.WorkflowID, Release: last.Release, RulesHash: last.RulesHash}
		if last.WorkflowRevision != nil {
			revision := int(*last.WorkflowRevision)
			h.Rules.WorkflowRevision = &revision
		}
	}
	usage, err := usagestore.TaskUsageOf(ctx, q, t.ID)
	if err != nil {
		return err
	}
	if usage.Total.Runs > 0 {
		total := usagestore.ToSums(usage.Total)
		h.Usage = &total
	}
	out.Handover = h
	return nil
}
