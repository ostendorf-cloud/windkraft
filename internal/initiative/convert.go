// SPDX-License-Identifier: Elastic-2.0

package initiative

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

func intPtr(v *int32) *int {
	if v == nil {
		return nil
	}
	i := int(*v)
	return &i
}

// summary converts an initiative row to the short form.
func summary(r sqlcgen.Initiative) gen.InitiativeSummary {
	return gen.InitiativeSummary{
		Id: r.ID, Number: int(r.Number), Title: r.Title, State: gen.InitiativeState(r.State),
		CurrentVersion: intPtr(r.CurrentVersion), ApprovedVersion: intPtr(r.ApprovedVersion),
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, StateChangedAt: r.StateChangedAt,
	}
}

// load returns the full form of an initiative: the latest concept, the
// approval and every round with its questions. It runs a fixed number of
// queries, whatever the number of rounds is.
func load(ctx context.Context, q *sqlcgen.Queries, r sqlcgen.Initiative) (gen.Initiative, error) {
	sum := summary(r)
	out := gen.Initiative{
		Id: sum.Id, Number: sum.Number, Title: sum.Title, State: sum.State,
		CurrentVersion: sum.CurrentVersion, ApprovedVersion: sum.ApprovedVersion,
		CreatedAt: sum.CreatedAt, UpdatedAt: sum.UpdatedAt, StateChangedAt: sum.StateChangedAt,
		Idea: r.Idea, CreatedByUserId: r.CreatedByUserID, Rounds: []gen.Round{}, WaitingTasks: []gen.WaitingTask{},
	}
	if r.CurrentVersion != nil {
		v, err := q.GetLatestInitiativeVersion(ctx, r.ID)
		if err != nil {
			return gen.Initiative{}, fmt.Errorf("load version: %w", err)
		}
		projects, err := q.ListInitiativeVersionProjects(ctx, []uuid.UUID{v.ID})
		if err != nil {
			return gen.Initiative{}, fmt.Errorf("load projects: %w", err)
		}
		ids := make([]uuid.UUID, 0, len(projects))
		for _, p := range projects {
			ids = append(ids, p.ProjectID)
		}
		c := conceptOf(v, ids)
		out.Concept = &gen.ConceptVersion{
			Version: int(v.Version), Sha256: hex.EncodeToString(v.Sha256), CreatedAt: v.CreatedAt,
			Concept: c.Concept, AcceptanceCriteria: c.AcceptanceCriteria, OutOfScope: c.OutOfScope,
			CostFrame: c.CostFrame, ProjectIds: c.ProjectIds,
		}
	}
	if r.ApprovedVersion != nil && r.ApprovedByUserID != nil && r.ApprovedAt != nil {
		out.Approval = &gen.InitiativeApproval{
			Version: int(*r.ApprovedVersion), Sha256: hex.EncodeToString(r.ApprovedSha256),
			ApprovedByUserId: *r.ApprovedByUserID, ApprovedAt: *r.ApprovedAt,
		}
	}
	rounds, err := q.ListInitiativeRounds(ctx, r.ID)
	if err != nil {
		return gen.Initiative{}, fmt.Errorf("load rounds: %w", err)
	}
	rows, err := q.ListInitiativeQuestions(ctx, r.ID)
	if err != nil {
		return gen.Initiative{}, fmt.Errorf("load questions: %w", err)
	}
	closed := map[uuid.UUID]bool{}
	for _, rd := range rounds {
		closed[rd.ID] = rd.AnsweredAt != nil
	}
	byRound := map[uuid.UUID][]gen.InitiativeQuestion{}
	for _, row := range rows {
		question, err := questionOf(row, closed[row.RoundID])
		if err != nil {
			return gen.Initiative{}, err
		}
		byRound[row.RoundID] = append(byRound[row.RoundID], question)
	}
	for _, rd := range rounds {
		questions := byRound[rd.ID]
		if questions == nil {
			questions = []gen.InitiativeQuestion{}
		}
		out.Rounds = append(out.Rounds, gen.Round{
			Number: int(rd.Number), Questions: questions, ConceptVersion: intPtr(rd.ConceptVersion),
			ChangeRequest: rd.ChangeRequest, AnsweredAt: rd.AnsweredAt, AnsweredByUserId: rd.AnsweredByUserID,
			CreatedAt: rd.CreatedAt,
		})
	}
	if out.WaitingTasks, err = waitingTasks(ctx, q, r.ID); err != nil {
		return gen.Initiative{}, err
	}
	return out, nil
}

// waitingTasks lists the tasks of the initiative that need the owner, with the
// open questions of each. The questions belong to the task, so a new round of
// the initiative never hides them.
func waitingTasks(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) ([]gen.WaitingTask, error) {
	rows, err := q.ListWaitingTasksOfInitiative(ctx, &id)
	if err != nil {
		return nil, fmt.Errorf("load waiting tasks: %w", err)
	}
	out := make([]gen.WaitingTask, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	questions, err := q.ListOpenQuestionsOfTasks(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load questions of waiting tasks: %w", err)
	}
	byTask := map[uuid.UUID][]gen.Question{}
	for _, qu := range questions {
		question, err := taskQuestionOf(qu)
		if err != nil {
			return nil, err
		}
		byTask[qu.TaskID] = append(byTask[qu.TaskID], question)
	}
	for _, r := range rows {
		w := gen.WaitingTask{
			Id: r.ID, Number: int(r.Number), Title: r.Title, ProjectId: r.ProjectID,
			Reason: gen.WaitingTaskReasonWaitingForPerson,
		}
		if r.State == "needs_attention" {
			w.Reason = gen.WaitingTaskReasonNeedsAttention
			if r.AttentionReason != nil {
				reason := gen.AttentionReason(*r.AttentionReason)
				w.AttentionReason = &reason
			}
		}
		if qs := byTask[r.ID]; len(qs) > 0 {
			w.Questions = &qs
		}
		out = append(out, w)
	}
	return out, nil
}

// taskQuestionOf builds the question of the API from the stored question of a
// task. A text question carries no kind, options or recommended options.
func taskQuestionOf(r sqlcgen.ListOpenQuestionsOfTasksRow) (gen.Question, error) {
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

// conceptOf builds the scope of a stored version.
func conceptOf(v sqlcgen.InitiativeVersion, projects []uuid.UUID) gen.ConceptInput {
	return gen.ConceptInput{
		Concept: v.Concept, AcceptanceCriteria: v.AcceptanceCriteria, OutOfScope: v.OutOfScope,
		CostFrame:  gen.CostFrame{Text: v.CostText, MaxCostMicros: v.CostMaxMicros},
		ProjectIds: projects,
	}
}

// questionOf builds the question of the API from a stored row. A text question
// carries no kind, options or recommended options, as in a task. The answer
// fields are null until the round is answered.
func questionOf(r sqlcgen.ListInitiativeQuestionsRow, closed bool) (gen.InitiativeQuestion, error) {
	out := gen.InitiativeQuestion{Id: r.QuestionID, Title: r.Title, Body: r.Body, Recommended: r.Recommended}
	if r.Kind != string(gen.Text) {
		kind := gen.QuestionKind(r.Kind)
		out.Kind = &kind
		var options []gen.QuestionOption
		if err := json.Unmarshal(r.Options, &options); err != nil {
			return gen.InitiativeQuestion{}, fmt.Errorf("read options: %w", err)
		}
		out.Options = &options
		if len(r.RecommendedOptions) > 0 {
			out.RecommendedOptions = &r.RecommendedOptions
		}
	}
	if closed {
		out.Answer = r.Answer
		selected := r.Selected
		if selected == nil {
			selected = []string{}
		}
		out.Selected = &selected
		yourself := r.DecideYourself
		out.DecideYourself = &yourself
	}
	return out, nil
}
