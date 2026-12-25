// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// The bounds of a result that the contract cannot state.
const (
	maxOpenQuestions = 20
	maxOpenTimes     = 10
	maxTimeNote      = 500
	minTimeAhead     = 5 * time.Minute
	maxTimeAhead     = 7 * 24 * time.Hour
	maxQuestionTasks = 20
)

// sortOperations are the actions of the small model.
var sortOperations = []string{opCreateTask, opCreateComment}

var _ engine.Turns = (*Gate)(nil)

var (
	specOnce sync.Once
	spec     *openapi3.T
	specErr  error
)

// contract is the contract of the server, loaded once.
func contract() (*openapi3.T, error) {
	specOnce.Do(func() { spec, specErr = gen.GetSpec() })
	if specErr != nil {
		return nil, fmt.Errorf("load the contract: %w", specErr)
	}
	return spec, nil
}

// bodySchema returns the schema of the request body of an operation, or nil.
func bodySchema(doc *openapi3.T, operation string) *openapi3.SchemaRef {
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			if op.OperationID != operation || op.RequestBody == nil {
				continue
			}
			if media := op.RequestBody.Value.Content.Get("application/json"); media != nil {
				return media.Schema
			}
		}
	}
	return nil
}

func invalid(format string, args ...any) error {
	return &engine.InvalidResult{Detail: fmt.Sprintf(format, args...)}
}

// visit checks a value against a schema and says which fields do not match,
// without quoting their content.
func visit(schema *openapi3.SchemaRef, value any, what string) error {
	err := schema.Value.VisitJSON(value, openapi3.MultiErrors(), openapi3.DisableSchemaErrorDetails())
	if err == nil {
		return nil
	}
	var names []string
	for _, f := range problem.Dedupe(problem.SchemaFields(err)) {
		names = append(names, f.Field+" ("+string(f.Code)+")")
	}
	if len(names) == 0 {
		return invalid("%s does not match the contract.", what)
	}
	return invalid("%s does not match the contract: %s.", what, strings.Join(names, ", "))
}

func hasNUL(v any) bool {
	switch t := v.(type) {
	case string:
		return strings.ContainsRune(t, 0)
	case []any:
		return slices.ContainsFunc(t, hasNUL)
	case map[string]any:
		for k, e := range t {
			if hasNUL(k) || hasNUL(e) {
				return true
			}
		}
	}
	return false
}

// parseResult reads the result file of a turn against OrchestratorTurnResult.
func parseResult(raw string) (gen.OrchestratorTurnResult, error) {
	var out gen.OrchestratorTurnResult
	if len(raw) > engine.MaxResultBytes {
		return out, invalid("The result file is larger than 1 MiB.")
	}
	var generic any
	if err := json.Unmarshal([]byte(raw), &generic); err != nil {
		return out, invalid("The result file is not valid JSON.")
	}
	if hasNUL(generic) {
		return out, invalid("The result holds a NUL character, which no text may hold.")
	}
	doc, err := contract()
	if err != nil {
		return out, err
	}
	schema := doc.Components.Schemas["OrchestratorTurnResult"]
	if schema == nil {
		return out, fmt.Errorf("the contract has no schema OrchestratorTurnResult")
	}
	if err := visit(schema, generic, "The result"); err != nil {
		return out, err
	}
	d := json.NewDecoder(bytes.NewReader([]byte(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(&out); err != nil {
		return out, invalid("The result file holds a field the contract does not have.")
	}
	if engine.SaysNothing(out.Comment) {
		return out, invalid(engine.PlaceholderDetail)
	}
	return out, nil
}

func list[T any](p *[]T) []T {
	if p == nil {
		return nil
	}
	return *p
}

// checkShape checks what a result of a stage may hold at all.
func checkShape(stage gen.OrchestratorTurnStage, r gen.OrchestratorTurnResult) error {
	extra := r.Notes != nil || r.SetTimes != nil || r.DropTimes != nil || r.CloseQuestions != nil
	switch r.Outcome {
	case gen.OutcomeBlocked:
		return nil
	case gen.OutcomeDecide:
		if stage != gen.StageSort {
			return invalid("The outcome decide is only for the first stage.")
		}
		if extra || r.Message != nil || r.Actions != nil {
			return invalid("With decide, the result holds the outcome and the comment only.")
		}
	case gen.OutcomeDone:
		if stage != gen.StageSort {
			if r.Notes == nil {
				return invalid("The notes are missing.")
			}
			return nil
		}
		if extra || (r.Message != nil && (r.Message.Questions != nil || r.Message.Cards != nil)) {
			return invalid("The first stage gives no notes, times, questions or cards. Use decide for them.")
		}
		for _, a := range list(r.Actions) {
			if !slices.Contains(sortOperations, a.Operation) {
				return invalid("The first stage only creates tasks and comments. Use decide for anything else.")
			}
		}
	default:
		return invalid("The outcome is not one of done, decide or blocked.")
	}
	return nil
}

// action turns a stored action into one of the gate.
func action(a gen.OrchestratorTurnAction, body []byte) (Action, error) {
	out := Action{
		Operation: a.Operation, TaskID: a.TaskId, WorkflowID: a.WorkflowId, RunID: a.RunId, RuleID: a.RuleId,
		ProjectID: a.ProjectId, RunnerID: a.RunnerId,
		Reason: a.Reason, Source: gen.SourceBuiltIn,
	}
	if body != nil {
		v, err := operations[a.Operation].decode(body)
		if err != nil {
			return out, fmt.Errorf("read the body of %s: %w", a.Operation, err)
		}
		out.Body = v
	}
	return out, nil
}

// checkActions checks the actions before anything is stored.
func checkActions(actions []gen.OrchestratorTurnAction, messages map[uuid.UUID]bool) error {
	doc, err := contract()
	if err != nil {
		return err
	}
	for i, a := range actions {
		what := fmt.Sprintf("actions.%d", i)
		if _, ok := operations[a.Operation]; !ok {
			return invalid("%s names an operation the orchestrator does not have.", what)
		}
		if CheckReason(a.Reason) != nil {
			return invalid("%s needs a reason of 1 to 1000 characters.", what)
		}
		if a.MessageId != nil && !messages[*a.MessageId] {
			return invalid("%s.message_id is no message of the input.", what)
		}
		for _, at := range list(a.BlockedByNew) {
			if a.Operation != opCreateTask || at < 0 || at >= i || actions[at].Operation != opCreateTask {
				return invalid("%s.blocked_by_new names positions of earlier createTask actions only.", what)
			}
		}
		if schema := bodySchema(doc, a.Operation); schema != nil && a.Body != nil {
			if err := visit(schema, a.Body, what+".body"); err != nil {
				return err
			}
		}
		raw, err := json.Marshal(a.Body)
		if err != nil {
			return invalid("%s.body cannot be read.", what)
		}
		if a.Body != nil {
			if err := operations[a.Operation].strict(raw); err != nil {
				return invalid("%s.body does not fit the operation or holds a field the contract does not have.", what)
			}
		}
	}
	return nil
}

// storedOption is one option of a question, without its effects.
type storedOption struct {
	Label       string  `json:"label"`
	Description *string `json:"description,omitempty"`
}

// question is a question or a card as it gets stored.
type question struct {
	params  sqlcgen.InsertQuestionParams
	effects []sqlcgen.InsertQuestionEffectParams
}

// effect checks one effect of an option against its task and returns the
// request it would answer.
func effect(ctx context.Context, tx *engine.Tx, taskID uuid.UUID, outcome string, comment *string, answers *[]gen.Answer) (gen.HumanResponse, error) {
	var out gen.HumanResponse
	_, snap, steps, err := tx.Snapshot(ctx, taskID, false)
	if err != nil {
		if errors.Is(err, problem.ErrNotFound) {
			return out, invalid("An effect names a task that does not exist.")
		}
		return out, err
	}
	if snap.State != engine.StateActive || snap.StepStatus == nil || *snap.StepStatus != engine.StatusWaitingForPerson ||
		snap.OpenRequestID == nil || snap.StepKey == nil {
		return out, invalid("An effect names a task without an open request.")
	}
	i := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == *snap.StepKey })
	if i < 0 {
		return out, invalid("An effect names a task whose step does not exist any more.")
	}
	key, ok := engine.KeyOfStep(steps[i])
	if !ok || key == gen.KeyConfirmAction || workflow.PersonOnly(steps[i]) {
		return out, invalid("An effect answers no approval that only a person gives and confirms no action step.")
	}
	if !slices.ContainsFunc(steps[i].Outcomes, func(o gen.Outcome) bool { return o.Key == outcome }) {
		return out, invalid("An effect names an outcome the step of its task does not have.")
	}
	if outcome == "reject" && (comment == nil || strings.TrimSpace(*comment) == "") {
		return out, invalid("An effect with reject needs a comment.")
	}
	return gen.HumanResponse{RequestId: *snap.OpenRequestID, Outcome: outcome, Comment: comment, Answers: answers}, nil
}

// taskIDs checks the tasks a question concerns and returns them once each.
func taskIDs(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) ([]uuid.UUID, error) {
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	if len(ids) > maxQuestionTasks {
		return nil, invalid("A question concerns at most %d tasks.", maxQuestionTasks)
	}
	if len(ids) == 0 {
		return []uuid.UUID{}, nil
	}
	found, err := q.ListQuestionTaskRefs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the tasks of a question: %w", err)
	}
	if len(found) != len(ids) {
		return nil, invalid("A question or card names a task that does not exist.")
	}
	return ids, nil
}

// questions checks the questions and cards of a result.
func questions(ctx context.Context, tx *engine.Tx, r gen.OrchestratorTurnResult) ([]question, error) {
	if r.Message == nil {
		return nil, nil
	}
	q := tx.Queries()
	var out []question
	for _, in := range list(r.Message.Questions) {
		if in.Recommended != nil && (*in.Recommended < 0 || *in.Recommended >= len(in.Options)) {
			return nil, invalid("The recommendation of a question names none of its options.")
		}
		item := question{}
		ids := slices.Clone(list(in.TaskIds))
		options := make([]storedOption, 0, len(in.Options))
		for n, o := range in.Options {
			seen := map[uuid.UUID]bool{}
			for _, e := range list(o.Effects) {
				if seen[e.TaskId] {
					return nil, invalid("An option has two effects on the same task.")
				}
				seen[e.TaskId] = true
				resp, err := effect(ctx, tx, e.TaskId, e.Outcome, e.Comment, e.Answers)
				if err != nil {
					return nil, err
				}
				raw, err := json.Marshal(resp)
				if err != nil {
					return nil, fmt.Errorf("store an effect: %w", err)
				}
				item.effects = append(item.effects, sqlcgen.InsertQuestionEffectParams{
					OptionIndex: int32(n), TaskID: e.TaskId, RequestID: resp.RequestId, Response: raw, //nolint:gosec // At most 5 options.
				})
				ids = append(ids, e.TaskId)
			}
			options = append(options, storedOption{Label: o.Label, Description: o.Description})
		}
		ids, err := taskIDs(ctx, q, ids)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(options)
		if err != nil {
			return nil, fmt.Errorf("store the options: %w", err)
		}
		item.params = sqlcgen.InsertQuestionParams{
			Kind: string(gen.KindQuestion), Title: in.Title, Body: in.Body, Options: raw, TaskIds: ids, Commands: []byte("[]"),
		}
		if in.Recommended != nil {
			n := int32(*in.Recommended) //nolint:gosec // Checked above.
			item.params.Recommended = &n
		}
		out = append(out, item)
	}
	for _, in := range list(r.Message.Cards) {
		ids, err := taskIDs(ctx, q, slices.Clone(list(in.TaskIds)))
		if err != nil {
			return nil, err
		}
		commands := list(in.Commands)
		if commands == nil {
			commands = []string{}
		}
		raw, err := json.Marshal(commands)
		if err != nil {
			return nil, fmt.Errorf("store the commands: %w", err)
		}
		item := question{params: sqlcgen.InsertQuestionParams{
			Kind: string(gen.KindCard), Title: in.Title, Body: in.Body, Options: []byte("[]"), TaskIds: ids, Commands: raw,
		}}
		if in.Expected != nil {
			item.params.Expected = *in.Expected
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, nil
	}
	open, err := q.CountOpenQuestions(ctx)
	if err != nil {
		return nil, fmt.Errorf("count the open questions: %w", err)
	}
	closing := map[uuid.UUID]bool{}
	for _, c := range list(r.CloseQuestions) {
		closing[c.Id] = true
	}
	if len(closing) > 0 {
		rows, err := q.ListOpenQuestions(ctx)
		if err != nil {
			return nil, fmt.Errorf("list the open questions: %w", err)
		}
		for _, row := range rows {
			if closing[row.ID] {
				open--
			}
		}
	}
	if int(open)+len(out) > maxOpenQuestions {
		return nil, invalid("At most %d questions and cards are open at once. Close some first.", maxOpenQuestions)
	}
	return out, nil
}

// checkTimes checks the times a result sets.
func checkTimes(ctx context.Context, q *sqlcgen.Queries, r gen.OrchestratorTurnResult, now time.Time) error {
	set := list(r.SetTimes)
	if len(set) == 0 {
		return nil
	}
	for _, t := range set {
		if ahead := t.At.Sub(now); ahead < minTimeAhead || ahead > maxTimeAhead {
			return invalid("A time lies 5 minutes to 7 days ahead. Now it is %s.", now.UTC().Format(time.RFC3339))
		}
		if utf8.RuneCountInString(t.Note) > maxTimeNote {
			return invalid("The note of a time has at most %d characters.", maxTimeNote)
		}
	}
	open, err := q.ListOpenTimes(ctx)
	if err != nil {
		return fmt.Errorf("list the times: %w", err)
	}
	n := len(open)
	for _, o := range open {
		if slices.Contains(list(r.DropTimes), o.ID) {
			n--
		}
	}
	if n+len(set) > maxOpenTimes {
		return invalid("At most %d times are open at once.", maxOpenTimes)
	}
	return nil
}

// Store implements engine.Turns.
func (g *Gate) Store(ctx context.Context, tx *engine.Tx, turn sqlcgen.OrchestratorTurn, result string) (bool, error) {
	r, err := parseResult(result)
	if err != nil {
		return false, err
	}
	stage := gen.OrchestratorTurnStage(turn.Stage)
	if err := checkShape(stage, r); err != nil {
		return false, err
	}
	q := tx.Queries()
	switch r.Outcome {
	case gen.OutcomeDecide:
		return true, nil
	case gen.OutcomeBlocked:
		if err := q.SetOrchestratorTurnResult(ctx, sqlcgen.SetOrchestratorTurnResultParams{
			ID: turn.ID, State: string(gen.TurnFailed), Comment: &r.Comment,
		}); err != nil {
			return false, fmt.Errorf("store the result: %w", err)
		}
		return false, nil
	case gen.OutcomeDone:
	}

	input, err := q.ListEventsOfTurn(ctx, &turn.ID)
	if err != nil {
		return false, fmt.Errorf("list the events of the turn: %w", err)
	}
	messages := map[uuid.UUID]bool{}
	for _, e := range input {
		if e.MessageID != nil {
			messages[*e.MessageID] = true
		}
	}
	actions := list(r.Actions)
	if err := checkActions(actions, messages); err != nil {
		return false, err
	}
	var notes []byte
	if r.Notes != nil {
		raw, err := q.GetNotesBefore(ctx)
		if err != nil && !db.IsNoRows(err) {
			return false, fmt.Errorf("read the notes: %w", err)
		}
		before, err := decodeNotes(raw)
		if err != nil {
			return false, err
		}
		if wrong := checkNotes(before, *r.Notes); wrong != "" {
			return false, &engine.InvalidResult{Detail: wrong}
		}
		if notes, err = json.Marshal(r.Notes); err != nil {
			return false, fmt.Errorf("store the notes: %w", err)
		}
	}
	if err := checkTimes(ctx, q, r, g.svc.Now()); err != nil {
		return false, err
	}
	asked, err := questions(ctx, tx, r)
	if err != nil {
		return false, err
	}
	return false, store(ctx, tx, turn, r, notes, actions, asked)
}

// storeMessage writes the message of a turn with its checked questions and
// cards.
func storeMessage(ctx context.Context, q *sqlcgen.Queries, turnID uuid.UUID, body string, asked []question) (uuid.UUID, error) {
	id, err := q.InsertOrchestratorMessage(ctx, sqlcgen.InsertOrchestratorMessageParams{
		Author: string(gen.AuthorOrchestrator), TurnID: &turnID, Body: body,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("store the message: %w", err)
	}
	for _, item := range asked {
		item.params.MessageID = id
		qid, err := q.InsertQuestion(ctx, item.params)
		if err != nil {
			return uuid.Nil, fmt.Errorf("store a question: %w", err)
		}
		for _, e := range item.effects {
			e.QuestionID = qid
			if err := q.InsertQuestionEffect(ctx, e); err != nil {
				return uuid.Nil, fmt.Errorf("store an effect: %w", err)
			}
		}
	}
	return id, nil
}

// store writes a checked result. Nothing in it can make the result invalid.
func store(ctx context.Context, tx *engine.Tx, turn sqlcgen.OrchestratorTurn, r gen.OrchestratorTurnResult,
	notes []byte, actions []gen.OrchestratorTurnAction, asked []question,
) error {
	q := tx.Queries()
	for _, c := range list(r.CloseQuestions) {
		if _, err := q.CloseQuestion(ctx, sqlcgen.CloseQuestionParams{ID: c.Id, Reason: &c.Reason}); err != nil {
			return fmt.Errorf("close a question: %w", err)
		}
	}
	if r.Message != nil {
		if _, err := storeMessage(ctx, q, turn.ID, r.Message.Body, asked); err != nil {
			return err
		}
	}
	// An action that names no message stands under the newest one of the input.
	var newest *uuid.UUID
	if id, err := q.NewestMessageOfInput(ctx, &turn.ID); err == nil {
		newest = &id
	} else if !db.IsNoRows(err) {
		return fmt.Errorf("read the newest message: %w", err)
	}
	for i, a := range actions {
		message := a.MessageId
		if message == nil {
			message = newest
		}
		raw, err := json.Marshal(a)
		if err != nil {
			return fmt.Errorf("store an action: %w", err)
		}
		if _, err := q.InsertTurnAction(ctx, sqlcgen.InsertTurnActionParams{
			TurnID: turn.ID, Position: int32(i), MessageID: message, Action: raw, State: string(gen.ActionPending), //nolint:gosec // At most 20.
		}); err != nil {
			return fmt.Errorf("store an action: %w", err)
		}
	}
	for _, id := range list(r.DropTimes) {
		if _, err := q.DropTime(ctx, id); err != nil {
			return fmt.Errorf("drop a time: %w", err)
		}
	}
	for _, t := range list(r.SetTimes) {
		if _, err := q.InsertTime(ctx, sqlcgen.InsertTimeParams{At: t.At, Note: t.Note, TurnID: turn.ID}); err != nil {
			return fmt.Errorf("store a time: %w", err)
		}
	}
	if err := q.FinishTurnEvents(ctx, &turn.ID); err != nil {
		return fmt.Errorf("finish the events: %w", err)
	}
	if err := q.SetOrchestratorTurnResult(ctx, sqlcgen.SetOrchestratorTurnResultParams{
		ID: turn.ID, State: string(gen.TurnPerforming), Comment: &r.Comment, Notes: notes,
	}); err != nil {
		return fmt.Errorf("store the result: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: turn.ID})
	return nil
}
