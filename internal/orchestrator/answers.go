// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/task"
)

// The states of an effect.
const (
	effectApplied = "applied"
	effectSkipped = "skipped"
)

func taskRef(id uuid.UUID, number int64, project uuid.UUID, title string) gen.OrchestratorTaskRef {
	return gen.OrchestratorTaskRef{Id: id, Number: int(number), ProjectId: project, Title: title}
}

type titleKey struct {
	request  uuid.UUID
	question string
}

// questionTitles returns the titles of the questions that effects answer, so
// that a person sees what each answer is for.
func questionTitles(ctx context.Context, q *sqlcgen.Queries, effects []sqlcgen.ListEffectsOfQuestionsRow) (map[titleKey]string, error) {
	requests := make([]uuid.UUID, 0, len(effects))
	for _, e := range effects {
		requests = append(requests, e.RequestID)
	}
	rows, err := q.ListQuestionTitlesOfRequests(ctx, requests)
	if err != nil {
		return nil, fmt.Errorf("list the titles of the questions: %w", err)
	}
	titles := make(map[titleKey]string, len(rows))
	for _, r := range rows {
		titles[titleKey{r.RequestID, r.QuestionID}] = r.Title
	}
	return titles, nil
}

// questionsToAPI reads the effects and tasks of questions.
func questionsToAPI(ctx context.Context, q *sqlcgen.Queries, rows []sqlcgen.ListQuestionsOfMessagesRow) ([]gen.OrchestratorQuestion, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	var ids, tasks []uuid.UUID
	for _, r := range rows {
		ids = append(ids, r.ID)
		tasks = append(tasks, r.TaskIds...)
	}
	effects, err := q.ListEffectsOfQuestions(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the effects: %w", err)
	}
	found, err := q.ListQuestionTaskRefs(ctx, tasks)
	if err != nil {
		return nil, fmt.Errorf("list the tasks of the questions: %w", err)
	}
	titles, err := questionTitles(ctx, q, effects)
	if err != nil {
		return nil, err
	}
	refs := map[uuid.UUID]gen.OrchestratorTaskRef{}
	for _, t := range found {
		refs[t.ID] = taskRef(t.ID, t.Number, t.ProjectID, t.Title)
	}
	out := make([]gen.OrchestratorQuestion, 0, len(rows))
	for _, r := range rows {
		var stored []storedOption
		if err := json.Unmarshal(r.Options, &stored); err != nil {
			return nil, fmt.Errorf("read the options: %w", err)
		}
		options := make([]map[string]any, len(stored))
		for n, o := range stored {
			list := []map[string]any{}
			for _, e := range effects {
				if e.QuestionID != r.ID || int(e.OptionIndex) != n {
					continue
				}
				var resp gen.HumanResponse
				if err := json.Unmarshal(e.Response, &resp); err != nil {
					return nil, fmt.Errorf("read an effect: %w", err)
				}
				comment, answers := "", []gen.OrchestratorEffectAnswer{}
				if resp.Comment != nil {
					comment = *resp.Comment
				}
				if resp.Answers != nil {
					for _, a := range *resp.Answers {
						answers = append(answers, gen.OrchestratorEffectAnswer{
							QuestionId: a.QuestionId, QuestionTitle: titles[titleKey{e.RequestID, a.QuestionId}],
							Answer: a.Answer, Selected: a.Selected, DecideYourself: a.DecideYourself,
							NoneSelected: a.NoneSelected,
						})
					}
				}
				list = append(list, map[string]any{
					"task": taskRef(e.TaskID, e.TaskNumber, e.TaskProjectID, e.TaskTitle), "outcome": resp.Outcome,
					"comment": comment, "answers": answers, "state": e.State,
				})
			}
			description := ""
			if o.Description != nil {
				description = *o.Description
			}
			options[n] = map[string]any{"label": o.Label, "description": description, "effects": list}
		}
		item := gen.OrchestratorQuestion{
			Id: r.ID, MessageId: r.MessageID, Kind: gen.OrchestratorQuestionKind(r.Kind), Title: r.Title, Body: r.Body,
			Expected: r.Expected, State: gen.OrchestratorQuestionState(r.State), AnswerId: r.AnswerID,
			AnsweredBy: r.AnsweredLogin, ClosedReason: r.ClosedReason, CreatedAt: r.CreatedAt,
			Tasks: []gen.OrchestratorTaskRef{}, Commands: []string{},
		}
		if err := remarshal(options, &item.Options); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(r.Commands, &item.Commands); err != nil {
			return nil, fmt.Errorf("read the commands: %w", err)
		}
		if r.Recommended != nil {
			n := int(*r.Recommended)
			item.Recommended = &n
		}
		if r.AnswerOption != nil {
			n := int(*r.AnswerOption)
			item.AnswerOption = &n
		}
		for _, id := range r.TaskIds {
			if ref, ok := refs[id]; ok {
				item.Tasks = append(item.Tasks, ref)
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// AnswerOrchestratorQuestion takes the answer of a person to a question or the
// output of a card.
func (h *Handlers) AnswerOrchestratorQuestion(ctx context.Context, req gen.AnswerOrchestratorQuestionRequestObject) (gen.AnswerOrchestratorQuestionResponseObject, error) {
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	var body gen.OrchestratorQuestionAnswer
	if req.Body != nil {
		body = *req.Body
	}
	if (body.Option == nil) == (body.Text == nil) {
		return nil, problem.Invalid(problem.FieldWithDetail("option", gen.InvalidFormat, "Give one of option and text."))
	}
	var out gen.OrchestratorQuestion
	err = h.gate.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		// Held, so the mode cannot change while the answer is stored.
		o, err := q.GetOrchestratorForShare(ctx)
		if err != nil && !db.IsNoRows(err) {
			return fmt.Errorf("read the orchestrator: %w", err)
		}
		off := err != nil || o.Mode == string(gen.ModeOff)
		row, err := q.GetQuestionForUpdate(ctx, req.QuestionId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock the question: %w", err)
		}
		if row.State != string(gen.QuestionOpen) {
			return problem.Conflict("The question is not open any more.")
		}
		// With the orchestrator off no turn reads an answer, so only one that
		// acts by itself is taken: an option with effects.
		if off {
			acts, err := optionActs(ctx, q, row.ID, body.Option)
			if err != nil {
				return err
			}
			if !acts {
				return problem.Conflict("The orchestrator is off: nobody reads this answer. Pick an option that changes a task, or switch the orchestrator on.")
			}
		}
		answered := sqlcgen.SetQuestionAnsweredParams{ID: row.ID, AnsweredBy: &u.ID}
		if body.Text != nil {
			answered.AnswerID, err = answerText(ctx, tx, u.ID, row, *body.Text)
		} else {
			answered.AnswerOption, err = pickOption(ctx, tx, u.ID, row, *body.Option)
		}
		if err != nil {
			return err
		}
		if err := q.SetQuestionAnswered(ctx, answered); err != nil {
			return fmt.Errorf("answer the question: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: row.ID})
		rows, err := q.ListQuestionsOfMessages(ctx, []uuid.UUID{row.MessageID})
		if err != nil {
			return fmt.Errorf("read the question: %w", err)
		}
		rows = slices.DeleteFunc(rows, func(r sqlcgen.ListQuestionsOfMessagesRow) bool { return r.ID != row.ID })
		items, err := questionsToAPI(ctx, q, rows)
		if err != nil {
			return err
		}
		out = items[0]
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.AnswerOrchestratorQuestion200JSONResponse(out), nil
}

// optionActs reports whether picking the option changes a task by itself.
func optionActs(ctx context.Context, q *sqlcgen.Queries, question uuid.UUID, option *int) (bool, error) {
	if option == nil {
		return false, nil
	}
	effects, err := q.ListEffectsOfQuestions(ctx, []uuid.UUID{question})
	if err != nil {
		return false, fmt.Errorf("list the effects: %w", err)
	}
	return slices.ContainsFunc(effects, func(e sqlcgen.ListEffectsOfQuestionsRow) bool { return int(e.OptionIndex) == *option }), nil
}

// answerText stores free text or the output of a card as a message. It goes to
// the strong model and changes no task.
func answerText(ctx context.Context, tx *engine.Tx, user uuid.UUID, row sqlcgen.OrchestratorQuestion, text string) (*uuid.UUID, error) {
	if err := checkMessage("text", text); err != nil {
		return nil, err
	}
	id, err := tx.Queries().InsertOrchestratorMessage(ctx, sqlcgen.InsertOrchestratorMessageParams{
		Author: string(gen.AuthorPerson), UserID: &user, Body: text,
	})
	if err != nil {
		return nil, fmt.Errorf("store the answer: %w", err)
	}
	what := "answers the question “" + row.Title + "”"
	if row.Kind == string(gen.KindCard) {
		what = "gives the output of the card “" + row.Title + "”"
	}
	return &id, tx.WakeOrchestrator(ctx, engine.WakeEvent{Kind: engine.WakeMessage, MessageID: &id, Detail: what})
}

// pickOption applies the effects of an option as the answers of the person, all
// in this transaction. A request that was answered meanwhile is skipped.
func pickOption(ctx context.Context, tx *engine.Tx, user uuid.UUID, row sqlcgen.OrchestratorQuestion, option int) (*int32, error) {
	q := tx.Queries()
	var options []storedOption
	if err := json.Unmarshal(row.Options, &options); err != nil {
		return nil, fmt.Errorf("read the options: %w", err)
	}
	if row.Kind != string(gen.KindQuestion) || option < 0 || option >= len(options) {
		return nil, problem.Invalid(problem.Field("option", gen.OutOfRange))
	}
	effects, err := q.ListEffectsOfQuestions(ctx, []uuid.UUID{row.ID})
	if err != nil {
		return nil, fmt.Errorf("list the effects: %w", err)
	}
	// One order for every answer, so two of them do not lock each other out.
	slices.SortFunc(effects, func(a, b sqlcgen.ListEffectsOfQuestionsRow) int { return bytes.Compare(a.TaskID[:], b.TaskID[:]) })
	for _, e := range effects {
		if int(e.OptionIndex) != option {
			continue
		}
		var resp gen.HumanResponse
		if err := json.Unmarshal(e.Response, &resp); err != nil {
			return nil, fmt.Errorf("read an effect: %w", err)
		}
		_, snap, _, err := tx.Snapshot(ctx, e.TaskID, true)
		if err != nil {
			return nil, err
		}
		state := effectSkipped
		if snap.State == engine.StateActive && snap.OpenRequestID != nil && *snap.OpenRequestID == e.RequestID {
			if _, err := task.Act(ctx, tx, engine.Person(&user), e.TaskID, task.PrepareRespond(ctx, resp)); err != nil {
				return nil, err
			}
			state = effectApplied
		}
		if err := q.SetEffectState(ctx, sqlcgen.SetEffectStateParams{
			QuestionID: row.ID, OptionIndex: e.OptionIndex, TaskID: e.TaskID, State: &state,
		}); err != nil {
			return nil, fmt.Errorf("store the effect: %w", err)
		}
	}
	n := int32(option) //nolint:gosec // At most 4.
	return &n, tx.WakeOrchestrator(ctx, engine.WakeEvent{
		Kind: engine.WakePersonDecided, Object: row.ID.String(),
		Detail: "A person picked “" + options[option].Label + "” for the question “" + row.Title + "”.",
	})
}
