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
		Idea: r.Idea, CreatedByUserId: r.CreatedByUserID, Rounds: []gen.Round{}, WorkingState: r.WorkingState,
	}
	messages, err := q.ListInitiativeMessages(ctx, r.ID)
	if err != nil {
		return gen.Initiative{}, fmt.Errorf("load messages: %w", err)
	}
	out.Messages = messagesOf(messages)
	turns, err := q.ListInitiativeTurns(ctx, r.ID)
	if err != nil {
		return gen.Initiative{}, fmt.Errorf("load turns: %w", err)
	}
	out.Turns = turnsOf(turns)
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
