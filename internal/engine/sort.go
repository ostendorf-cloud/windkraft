// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// The sorting of a message is a session of the step sort with one run. Like a
// turn it never resumes: its input is built from the stored state. The agent
// only chooses: the server checks the result and performs the one action.
const (
	sortStepKey  = "sort"
	sortStepName = "Sorting"
	// sortTimeout is how long a sorting may run.
	sortTimeout = 900
)

// The states of a message.
const (
	messagePending = "pending"
	messageRunning = "running"
)

// SortedAs says what the sorting of a message did.
type SortedAs struct {
	// Action is task, chat or continue.
	Action string
	// TaskID is the task that was created, for the action task.
	TaskID *uuid.UUID
	// InitiativeID is the chat that was opened or that got the message, for the
	// actions chat and continue.
	InitiativeID *uuid.UUID
}

// SortActions performs the checked result of a sorting in the transaction of
// the caller. It answers a *problem.Error for a result the rules refuse, and
// then writes nothing.
type SortActions interface {
	Apply(ctx context.Context, tx *Tx, msg sqlcgen.Message, res gen.MessageSortResult) (SortedAs, error)
}

// SetSortActions sets what performs the result of a sorting. Without it every
// sorting fails. Call it before the scheduler runs.
func (s *Service) SetSortActions(a SortActions) { s.sortActions = a }

// SortObserver is the part of an Observer that counts the sortings. An
// observer that does not implement it counts nothing.
type SortObserver interface {
	// SortStarted is called when the run of a sorting starts.
	SortStarted()
	// SortFinished is called when a sorting ended with its action: task, chat,
	// continue, blocked or failed.
	SortFinished(action string)
}

var (
	sortSchemaOnce sync.Once
	sortSchema     *openapi3.SchemaRef
	sortSchemaErr  error
)

func sortResultSchema() (*openapi3.SchemaRef, error) {
	sortSchemaOnce.Do(func() {
		spec, err := gen.GetSpec()
		if err != nil {
			sortSchemaErr = fmt.Errorf("load the contract: %w", err)
			return
		}
		sortSchema = spec.Components.Schemas["MessageSortResult"]
		if sortSchema == nil {
			sortSchemaErr = errors.New("the contract has no schema MessageSortResult")
		}
	})
	return sortSchema, sortSchemaErr
}

// sortFields are the fields of a result besides outcome and comment, by outcome.
var sortFields = map[gen.MessageSortOutcome]struct{ required, optional []string }{
	gen.MessageSortOutcomeTask:     {[]string{"project_id", "title", "description"}, []string{"priority"}},
	gen.MessageSortOutcomeChat:     {[]string{"title", "idea"}, nil},
	gen.MessageSortOutcomeContinue: {[]string{"initiative_number", "text"}, nil},
	gen.MessageSortOutcomeBlocked:  {nil, nil},
}

// ParseSortResult reads the result file of a sorting and checks it against the
// schema MessageSortResult. A result names exactly one outcome and holds the
// fields of that outcome and no others. An error of type *errInvalidResult says
// what is wrong without quoting the content.
func ParseSortResult(raw string) (gen.MessageSortResult, error) {
	if len(raw) > MaxResultBytes {
		return gen.MessageSortResult{}, &errInvalidResult{"The result file is larger than 1 MiB."}
	}
	var generic any
	if err := json.Unmarshal([]byte(raw), &generic); err != nil {
		return gen.MessageSortResult{}, &errInvalidResult{"The result file is not valid JSON."}
	}
	if hasNUL(generic) {
		return gen.MessageSortResult{}, &errInvalidResult{"The result holds a NUL character, which no text may hold."}
	}
	obj, ok := generic.(map[string]any)
	if !ok {
		return gen.MessageSortResult{}, &errInvalidResult{"The result does not match the contract."}
	}
	outcome, _ := obj["outcome"].(string)
	fields, known := sortFields[gen.MessageSortOutcome(outcome)]
	if !known {
		return gen.MessageSortResult{}, &errInvalidResult{"The outcome of a sorting is task, chat, continue or blocked."}
	}
	if outcome == string(gen.MessageSortOutcomeBlocked) {
		// A blocked result carries its comment only, like a blocked turn.
		comment, _ := obj["comment"].(string)
		if utf8.RuneCountInString(comment) > 20000 {
			return gen.MessageSortResult{}, &errInvalidResult{"The result does not match the contract: comment (too_long)."}
		}
		return gen.MessageSortResult{Outcome: gen.MessageSortOutcomeBlocked, Comment: comment}, nil
	}
	allowed := map[string]bool{"outcome": true, "comment": true}
	for _, f := range fields.required {
		allowed[f] = true
		if _, ok := obj[f]; !ok {
			return gen.MessageSortResult{}, &errInvalidResult{"The outcome " + outcome + " needs the field " + f + "."}
		}
	}
	for _, f := range fields.optional {
		allowed[f] = true
	}
	for f := range obj {
		if !allowed[f] {
			return gen.MessageSortResult{}, &errInvalidResult{"The outcome " + outcome + " takes no field " + f + "."}
		}
	}
	schema, err := sortResultSchema()
	if err != nil {
		return gen.MessageSortResult{}, err
	}
	if err := schema.Value.VisitJSON(generic, openapi3.MultiErrors(), openapi3.DisableSchemaErrorDetails()); err != nil {
		names := []string{}
		for _, f := range problem.Dedupe(problem.SchemaFields(err)) {
			names = append(names, f.Field+" ("+string(f.Code)+")")
		}
		if len(names) == 0 {
			return gen.MessageSortResult{}, &errInvalidResult{"The result does not match the contract."}
		}
		return gen.MessageSortResult{}, &errInvalidResult{"The result does not match the contract: " + strings.Join(names, ", ") + "."}
	}
	if id, ok := obj["project_id"].(string); ok {
		if parsed, err := uuid.Parse(id); err != nil || parsed == uuid.Nil {
			return gen.MessageSortResult{}, &errInvalidResult{"The result does not match the contract: project_id (invalid_format)."}
		}
	}
	var out gen.MessageSortResult
	if err := json.NewDecoder(bytes.NewReader([]byte(raw))).Decode(&out); err != nil {
		return gen.MessageSortResult{}, &errInvalidResult{"The result file cannot be read."}
	}
	return out, nil
}

// placeSorts starts the pending sortings on a runner that offers the provider
// of the choice of the chats, has a free slot and whose account may take the
// run. It shares the places with the turns.
func (t *tick) placeSorts(ctx context.Context, q *sqlcgen.Queries) error {
	c, err := t.chatSlots(ctx, q)
	if err != nil || c == nil {
		return err
	}
	rows, err := q.ListPendingMessages(ctx, batch)
	if err != nil {
		return fmt.Errorf("list pending messages: %w", err)
	}
	var errs []error
	for _, m := range rows {
		opt := c.take(t)
		if opt == nil {
			break // No runner has a free slot and an eligible account now.
		}
		if err := t.s.startSort(ctx, m.ID, opt.r.id, c.choice(t, opt)); err != nil {
			opt.r.busy[opt.agentType]--
			errs = append(errs, fmt.Errorf("start sorting of message %s: %w", m.ID, err))
		}
	}
	return errors.Join(errs...)
}

// startSort starts the run of a pending message: it builds the input from the
// stored state, creates the session and the run, marks the message running and,
// after the commit, sends the start frame. When the frame cannot be sent the
// message waits again.
func (s *Service) startSort(ctx context.Context, messageID, runnerID uuid.UUID, choice startChoice) error {
	var start RunStart
	var runID uuid.UUID
	// started is false when the sorting ended without a run: there is no frame to send.
	var started bool
	err := s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		if err := holdRunner(ctx, q, runnerID); err != nil {
			return err
		}
		msg, err := q.GetMessageForUpdate(ctx, messageID)
		if db.IsNoRows(err) {
			return errSkip
		}
		if err != nil {
			return fmt.Errorf("lock message: %w", err)
		}
		if msg.State != messagePending {
			return errSkip
		}
		settings, err := q.GetSettings(ctx)
		if err != nil {
			return fmt.Errorf("load settings: %w", err)
		}
		if settings.SkillsRepositoryUrl == "" || settings.SkillsRef == "" {
			return s.failSort(ctx, tx, msg, NoSkillsRepositoryDetail, nil)
		}
		source := SkillsSource{RepositoryURL: settings.SkillsRepositoryUrl, Ref: settings.SkillsRef, Names: []string{}}

		in, err := s.sortInput(ctx, q, msg)
		if err != nil {
			return err
		}
		text, err := brief.BuildSort(in)
		if errors.Is(err, brief.ErrOverBound) {
			return s.failSort(ctx, tx, msg, "input over the bound", nil)
		}
		if err != nil {
			return err
		}

		sessionID, err := s.sortSession(ctx, tx, msg.ID, runnerID, choice)
		if err != nil {
			return err
		}
		next, err := q.NextAttempt(ctx, sessionID)
		if err != nil {
			return fmt.Errorf("next attempt: %w", err)
		}
		account, family := choice.account, choice.family
		runID, err = q.InsertRun(ctx, sqlcgen.InsertRunParams{SessionID: sessionID, Attempt: next.Attempt, Account: &account, Family: &family, SkillsRepositoryUrl: &source.RepositoryURL})
		if err != nil {
			return fmt.Errorf("insert run: %w", err)
		}
		readToken := ""
		if access, err := q.GetRunnerReadAccess(ctx, runnerID); err != nil {
			return fmt.Errorf("load read access of the runner: %w", err)
		} else if access {
			tok, hash, err := token.GenerateRead()
			if err != nil {
				return fmt.Errorf("make read token: %w", err)
			}
			if err := q.SetRunReadToken(ctx, sqlcgen.SetRunReadTokenParams{RunID: runID, Hash: hash}); err != nil {
				return fmt.Errorf("store read token: %w", err)
			}
			readToken = tok
		}
		if err := q.StartMessage(ctx, sqlcgen.StartMessageParams{ID: msg.ID, RunID: &runID}); err != nil {
			return fmt.Errorf("mark message running: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID})
		tx.Publish(events.Event{Kind: events.KindMessage, ID: msg.ID})
		if obs, ok := s.observer.(SortObserver); ok {
			tx.After(func(context.Context) { obs.SortStarted() })
		}
		if s.observer != nil {
			wait, agentType := max(s.now().Sub(msg.CreatedAt), 0), choice.agentType
			obs := s.observer
			tx.After(func(context.Context) { obs.RunStarted(agentType, wait) })
		}
		start = RunStart{
			RunID: runID, SessionID: sessionID, MessageID: msg.ID, StepKey: sortStepKey,
			AgentType: choice.agentType, Model: choice.model, Thinking: choice.thinking, Account: choice.account, Brief: text,
			TimeoutSeconds: sortTimeout, Cols: terminalCols, Rows: terminalRows, ReadToken: readToken, Skills: source,
		}
		started = true
		return nil
	})
	if err == errSkip { //nolint:errorlint // The sentinel is returned as it is.
		return nil
	}
	if err != nil || !started {
		return err
	}
	if s.hub == nil {
		return s.sortNotSent(ctx, messageID, runID, "No runner hub is connected.")
	}
	if err := s.hub.StartRun(ctx, runnerID, start); err != nil {
		return s.sortNotSent(ctx, messageID, runID, err.Error())
	}
	return nil
}

// sortSession returns the alive session of the message on the runner, or a new
// one. A session on another runner ends: a sorting is a fresh start anywhere.
func (s *Service) sortSession(ctx context.Context, tx *Tx, messageID, runnerID uuid.UUID, choice startChoice) (uuid.UUID, error) {
	q := tx.Queries()
	alive, err := q.GetAliveMessageSession(ctx, sqlcgen.GetAliveMessageSessionParams{MessageID: &messageID, StepKey: sortStepKey})
	switch {
	case err == nil && alive.RunnerID == runnerID && alive.AgentType == choice.agentType && alive.Account == choice.account && alive.Model == choice.model && alive.Thinking == choice.thinking:
		return alive.ID, nil
	case err == nil:
		if err := q.EndSession(ctx, alive.ID); err != nil {
			return uuid.Nil, fmt.Errorf("end session: %w", err)
		}
	case !db.IsNoRows(err):
		return uuid.Nil, fmt.Errorf("load session: %w", err)
	}
	id, err := q.InsertMessageSession(ctx, sqlcgen.InsertMessageSessionParams{
		MessageID: &messageID, StepKey: sortStepKey, StepName: sortStepName, RunnerID: runnerID,
		Account: choice.account, AgentType: choice.agentType, Model: choice.model, Thinking: choice.thinking,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert session: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindSession, ID: id})
	return id, nil
}

// sortInput reads the bounded input of a sorting from the stored state: the
// message, the projects that are not archived and the newest open chats.
func (s *Service) sortInput(ctx context.Context, q *sqlcgen.Queries, msg sqlcgen.Message) (brief.SortInput, error) {
	in := brief.SortInput{Message: msg.Body}
	projects, err := q.ListProjectsForLookup(ctx)
	if err != nil {
		return in, fmt.Errorf("list projects: %w", err)
	}
	for _, p := range projects {
		in.Projects = append(in.Projects, brief.SortProject{ID: p.ID.String(), Name: p.Name, RepositoryURL: p.RepositoryUrl})
	}
	chats, err := q.ListOpenInitiativesForSort(ctx)
	if err != nil {
		return in, fmt.Errorf("list chats: %w", err)
	}
	for _, c := range chats {
		in.Chats = append(in.Chats, brief.SortChat{Number: c.Number, Title: c.Title, State: c.State, Idea: c.Idea})
	}
	return in, nil
}

// sortNotSent undoes a run whose start frame could not be sent: the run is
// lost, the session ends and the message waits again without counting an attempt.
func (s *Service) sortNotSent(ctx context.Context, messageID, runID uuid.UUID, detail string) error {
	s.logger.WarnContext(ctx, "start frame of a sorting not sent", "message_id", messageID, "run_id", runID, "error", detail)
	return s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		d := "The start frame could not be sent."
		if err := tx.endRun(ctx, sqlcgen.EndRunParams{ID: runID, State: "lost", FailureDetail: &d}); err != nil {
			return err
		}
		if err := q.EndSessionOfRunIfUnstarted(ctx, runID); err != nil {
			return fmt.Errorf("end session: %w", err)
		}
		msg, err := q.GetMessageOfRunForUpdate(ctx, &runID)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock message: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID})
		if msg.State != messageRunning {
			return nil
		}
		return s.requeueSort(ctx, tx, msg, d, 1)
	})
}

// failSort ends a sorting that did nothing: the message is failed with the
// reason, its session ends and the change is published. The caller holds the
// lock of the message.
func (s *Service) failSort(ctx context.Context, tx *Tx, msg sqlcgen.Message, detail string, comment *string) error {
	q := tx.Queries()
	detail = boundDetail(detail)
	if err := q.FailMessage(ctx, sqlcgen.FailMessageParams{ID: msg.ID, FailureDetail: &detail, Comment: comment}); err != nil {
		return fmt.Errorf("fail message: %w", err)
	}
	if err := s.endSortSession(ctx, tx, msg.ID); err != nil {
		return err
	}
	tx.Publish(events.Event{Kind: events.KindMessage, ID: msg.ID})
	if obs, ok := s.observer.(SortObserver); ok {
		action := "failed"
		if comment != nil {
			action = "blocked"
		}
		tx.After(func(context.Context) { obs.SortFinished(action) })
	}
	return nil
}

// boundDetail bounds the failure detail of a message, which the database holds
// up to 4000 characters.
func boundDetail(s string) string {
	s = bound(s)
	const limit = 4000
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit])
}

func (s *Service) endSortSession(ctx context.Context, tx *Tx, messageID uuid.UUID) error {
	q := tx.Queries()
	alive, err := q.GetAliveMessageSession(ctx, sqlcgen.GetAliveMessageSessionParams{MessageID: &messageID, StepKey: sortStepKey})
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load session: %w", err)
	}
	if err := q.EndSession(ctx, alive.ID); err != nil {
		return fmt.Errorf("end session: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindSession, ID: alive.ID})
	return nil
}

// requeueSort puts a message back to pending after a failed run. The session
// stays alive, so the repeat is attempt 2 of the same session.
func (s *Service) requeueSort(ctx context.Context, tx *Tx, msg sqlcgen.Message, detail string, refund int32) error {
	detail = boundDetail(detail)
	if err := tx.Queries().RequeueMessage(ctx, sqlcgen.RequeueMessageParams{ID: msg.ID, FailureDetail: &detail, Refund: refund}); err != nil {
		return fmt.Errorf("requeue message: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindMessage, ID: msg.ID})
	tx.After(func(context.Context) { s.Wake() })
	return nil
}

// sortFinished handles the end of the run of a sorting. A valid result is
// performed in this transaction, so a message is sorted exactly once. A failed
// run repeats once. An invalid result, or a result the rules refuse, fails the
// message at once: the same input would give the same refusal.
func (r *ReportsHandler) sortFinished(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, fin RunFinished, forced *failure) error {
	s := r.s
	q := tx.Queries()
	runID := run.ID
	msg, err := q.GetMessageOfRunForUpdate(ctx, &runID)
	if db.IsNoRows(err) {
		msg = sqlcgen.Message{}
	} else if err != nil {
		return fmt.Errorf("lock message: %w", err)
	}
	live := msg.ID != uuid.Nil && msg.State == messageRunning && msg.RunID != nil && *msg.RunID == runID
	tx.Publish(events.Event{Kind: events.KindRun, ID: runID})

	end := func(state string, outcome *string, f *failure) error {
		p := sqlcgen.EndRunParams{ID: runID, State: state, Outcome: outcome, ExitCode: toInt32(fin.ExitCode)}
		if f != nil {
			p.FailureDetail = &f.detail
			if state == "failed" {
				p.Failure = &f.kind
			}
		}
		return tx.endRun(ctx, p)
	}
	fail := func(detail string) error { return s.failSort(ctx, tx, msg, detail, nil) }

	if fin.Stopped {
		if err := end("stopped", nil, nil); err != nil || !live {
			return err
		}
		return fail("The run was stopped.")
	}
	if !live {
		return end("stopped", nil, &failure{kind: "runner_error", detail: "The sorting moved on while the run was alive."})
	}

	f := classify(fin)
	if forced != nil {
		f = forced
	}
	if f != nil {
		if err := end("failed", nil, f); err != nil {
			return err
		}
		if f.usageLimit {
			if err := r.pause(ctx, q, run.RunnerID, run.AgentType, fin.UsageLimitUntil); err != nil {
				return err
			}
			tx.Publish(events.Event{Kind: events.KindScheduler})
			// A usage limit counts no failure: the sorting starts again after the pause.
			return s.requeueSort(ctx, tx, msg, f.detail, 1)
		}
		if f.kind != "invalid_result" && msg.Attempts < maxFailures {
			return s.requeueSort(ctx, tx, msg, f.detail, 0)
		}
		return fail(f.detail)
	}

	result, perr := ParseSortResult(*fin.Result)
	var invalid *errInvalidResult
	if errors.As(perr, &invalid) {
		f := &failure{kind: "invalid_result", detail: invalid.detail}
		if err := end("failed", nil, f); err != nil {
			return err
		}
		return fail(f.detail)
	}
	if perr != nil {
		return perr
	}
	if result.Outcome == gen.MessageSortOutcomeBlocked {
		outcome := string(result.Outcome)
		if err := end("succeeded", &outcome, nil); err != nil {
			return err
		}
		comment := result.Comment
		return s.failSort(ctx, tx, msg, "Blocked: "+result.Comment, &comment)
	}

	if s.sortActions == nil {
		return fail("Nothing is set up to perform a sorting.")
	}
	sorted, err := s.sortActions.Apply(ctx, tx, msg, result)
	var pe *problem.Error
	if errors.As(err, &pe) {
		detail := refusalText(pe)
		if e := end("failed", nil, &failure{kind: "invalid_result", detail: "The sorting was refused: " + detail}); e != nil {
			return e
		}
		return fail("The sorting was refused: " + detail)
	}
	if err != nil {
		return err
	}
	comment := result.Comment
	if err := q.SortMessage(ctx, sqlcgen.SortMessageParams{
		ID: msg.ID, Action: &sorted.Action, TaskID: sorted.TaskID, InitiativeID: sorted.InitiativeID, Comment: &comment,
	}); err != nil {
		return fmt.Errorf("sort message: %w", err)
	}
	outcome := string(result.Outcome)
	if err := end("succeeded", &outcome, nil); err != nil {
		return err
	}
	if err := s.endSortSession(ctx, tx, msg.ID); err != nil {
		return err
	}
	tx.Publish(events.Event{Kind: events.KindMessage, ID: msg.ID})
	if obs, ok := s.observer.(SortObserver); ok {
		action := sorted.Action
		tx.After(func(context.Context) { obs.SortFinished(action) })
	}
	s.countTurnTokens(ctx, tx, runID)
	return nil
}

// refusalText says in a sentence why the rules refused a result.
func refusalText(pe *problem.Error) string {
	detail := pe.Title
	if pe.Detail != "" {
		detail = pe.Detail
	}
	if len(pe.Fields) > 0 {
		names := make([]string, 0, len(pe.Fields))
		for _, f := range pe.Fields {
			names = append(names, f.Field+" ("+string(f.Code)+")")
		}
		detail += ": " + strings.Join(names, ", ")
	}
	return detail
}

// loseSortRun ends the run of a sorting that was lost. A lost runner fails the
// sorting. A run that never started repeats like a failed run.
func (s *Service) loseSortRun(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, detail string, noRepeat bool) error {
	q := tx.Queries()
	d := detail
	if err := tx.endRun(ctx, sqlcgen.EndRunParams{ID: run.ID, State: "lost", FailureDetail: &d}); err != nil {
		return err
	}
	tx.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	runID := run.ID
	msg, err := q.GetMessageOfRunForUpdate(ctx, &runID)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock message: %w", err)
	}
	if msg.State != messageRunning {
		return nil
	}
	if !noRepeat && msg.Attempts < maxFailures {
		return s.requeueSort(ctx, tx, msg, detail, 0)
	}
	return s.failSort(ctx, tx, msg, detail, nil)
}

// refusedSort puts the message of a run the runner refused back in the queue.
// The refusal is no failure of the sorting: the attempt is given back.
func (s *Service) refusedSort(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, detail string) error {
	tx.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	runID := run.ID
	msg, err := tx.Queries().GetMessageOfRunForUpdate(ctx, &runID)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock message: %w", err)
	}
	if msg.State != messageRunning {
		return nil
	}
	return s.requeueSort(ctx, tx, msg, detail, 1)
}
