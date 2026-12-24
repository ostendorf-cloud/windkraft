// SPDX-License-Identifier: Elastic-2.0

package engine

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
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/initiative"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/question"
	"github.com/ostendorf-cloud/windkraft/internal/token"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// A turn of the conversation about an initiative is a session of the step
// converse with one run. It never resumes: the input of every turn is built
// again from the stored state, so it stays bounded however long the
// conversation grows.
const (
	turnStepKey  = "converse"
	turnStepName = "Conversation"
	// turnTimeout is how long a turn may run.
	turnTimeout = 1800
	// maxWorkingStateChars is the limit of the working state in the contract.
	maxWorkingStateChars = 6000
)

// SetDecisions sets the source of the decisions that apply to an initiative.
// Without one, no decisions are configured. Call it before the scheduler runs.
func (s *Service) SetDecisions(d initiative.DecisionSource) {
	if d == nil {
		d = initiative.NoDecisions{}
	}
	s.decisions = d
}

// TurnObserver is the part of an Observer that counts the turns of the
// conversation. An observer that does not implement it counts nothing.
type TurnObserver interface {
	// TurnBrief is called with the size of the input of a turn that started.
	TurnBrief(bytes int)
	// TurnTokens is called with the tokens of the run of a turn that ended.
	TurnTokens(input, output, cacheRead int64)
}

var (
	turnSchemaOnce sync.Once
	turnSchema     *openapi3.SchemaRef
	turnSchemaErr  error
)

func turnResultSchema() (*openapi3.SchemaRef, error) {
	turnSchemaOnce.Do(func() {
		spec, err := gen.GetSpec()
		if err != nil {
			turnSchemaErr = fmt.Errorf("load the contract: %w", err)
			return
		}
		turnSchema = spec.Components.Schemas["InitiativeTurnResult"]
		if turnSchema == nil {
			turnSchemaErr = errors.New("the contract has no schema InitiativeTurnResult")
		}
	})
	return turnSchema, turnSchemaErr
}

// ParseTurnResult reads the result file of a turn and checks it against the
// schema InitiativeTurnResult. An error of type *errInvalidResult says what is
// wrong without quoting the content.
func ParseTurnResult(raw string) (gen.InitiativeTurnResult, error) {
	if len(raw) > MaxResultBytes {
		return gen.InitiativeTurnResult{}, &errInvalidResult{"The result file is larger than 1 MiB."}
	}
	var generic any
	if err := json.Unmarshal([]byte(raw), &generic); err != nil {
		return gen.InitiativeTurnResult{}, &errInvalidResult{"The result file is not valid JSON."}
	}
	if hasNUL(generic) {
		return gen.InitiativeTurnResult{}, &errInvalidResult{"The result holds a NUL character, which no text may hold."}
	}
	if m, ok := generic.(map[string]any); ok && m["outcome"] == "blocked" {
		// A blocked result carries its comment only.
		comment, _ := m["comment"].(string)
		if utf8.RuneCountInString(comment) > 20000 {
			return gen.InitiativeTurnResult{}, &errInvalidResult{"The result does not match the contract: comment (too_long)."}
		}
		return gen.InitiativeTurnResult{Outcome: "blocked", Comment: comment}, nil
	}
	if normalizeOptions(generic) {
		b, err := json.Marshal(generic)
		if err != nil {
			return gen.InitiativeTurnResult{}, &errInvalidResult{"The result file cannot be read."}
		}
		raw = string(b)
	}
	schema, err := turnResultSchema()
	if err != nil {
		return gen.InitiativeTurnResult{}, err
	}
	if err := schema.Value.VisitJSON(generic, openapi3.MultiErrors(), openapi3.DisableSchemaErrorDetails()); err != nil {
		fields := problem.Dedupe(problem.SchemaFields(err))
		names := make([]string, 0, len(fields))
		for _, f := range fields {
			names = append(names, f.Field+" ("+string(f.Code)+")")
		}
		if len(names) == 0 {
			return gen.InitiativeTurnResult{}, &errInvalidResult{"The result does not match the contract."}
		}
		return gen.InitiativeTurnResult{}, &errInvalidResult{"The result does not match the contract: " + strings.Join(names, ", ") + "."}
	}
	var out gen.InitiativeTurnResult
	if err := json.NewDecoder(bytes.NewReader([]byte(raw))).Decode(&out); err != nil {
		return gen.InitiativeTurnResult{}, &errInvalidResult{"The result file cannot be read."}
	}
	if utf8.RuneCountInString(out.WorkingState) > maxWorkingStateChars {
		return gen.InitiativeTurnResult{}, &errInvalidResult{"The result does not match the contract: working_state (too_long)."}
	}
	switch out.Outcome {
	case "questions":
		if out.Questions == nil {
			return gen.InitiativeTurnResult{}, &errInvalidResult{"The outcome questions needs the field questions."}
		}
		if out.Concept != nil {
			return gen.InitiativeTurnResult{}, &errInvalidResult{"The outcome questions takes no field concept."}
		}
	case "concept":
		if out.Concept == nil {
			return gen.InitiativeTurnResult{}, &errInvalidResult{"The outcome concept needs the field concept."}
		}
		if out.Questions != nil {
			return gen.InitiativeTurnResult{}, &errInvalidResult{"The outcome concept takes no field questions."}
		}
	default:
		return gen.InitiativeTurnResult{}, &errInvalidResult{"The outcome of a turn is questions, concept or blocked."}
	}
	if out.Questions != nil {
		seen := map[string]bool{}
		for _, q := range *out.Questions {
			if seen[q.Id] {
				return gen.InitiativeTurnResult{}, &errInvalidResult{"Two questions of the result have the same id."}
			}
			seen[q.Id] = true
			if msg := question.CheckOptions(q); msg != "" {
				return gen.InitiativeTurnResult{}, &errInvalidResult{msg}
			}
		}
	}
	return out, nil
}

// placeTurns starts the pending turns of initiatives that have no running
// turn, on a runner that offers the provider of the choice, has a free slot
// and whose account may take the run. The choice is initiative_run, else the
// default of the installation, else any provider. The brief of a turn tells
// the agent to read the repositories of the projects it lists, so a turn
// counts as a run of a private project only when no listed project is public:
// with one public project, an account without public_projects is not eligible.
// A turn is not independent and has no writer families.
func (t *tick) placeTurns(ctx context.Context, q *sqlcgen.Queries) error {
	settings, err := q.GetSettings(ctx)
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}
	if !settings.InitiativeTurns {
		return nil
	}
	chats, err := workflow.ChoiceFromJSON(settings.InitiativeRun)
	if err != nil {
		return err
	}
	c, err := t.chatSlots(ctx, q, chats)
	if err != nil || c == nil {
		return err
	}
	rows, err := q.ListPendingInitiativeTurns(ctx, batch)
	if err != nil {
		return fmt.Errorf("list pending turns: %w", err)
	}
	var errs []error
	for _, turn := range rows {
		opt := c.take(t)
		if opt == nil {
			break // No runner has a free slot and an eligible account now.
		}
		if err := t.s.startTurn(ctx, turn.ID, turn.InitiativeID, opt.r.id, t.startChoiceOf(opt)); err != nil {
			opt.c.busy--
			errs = append(errs, fmt.Errorf("start turn %s: %w", turn.ID, err))
		}
	}
	return errors.Join(errs...)
}

// chatSlots is where the short runs without a task are placed: the turns of the
// chats and of the orchestrator.
type chatSlots struct {
	p       *placement
	runners []*runnerState
}

// chatSlots returns the places for a run of a choice, else of the default of
// the installation, else of any provider. It returns nil when the choice names
// an account that does not exist.
func (t *tick) chatSlots(ctx context.Context, q *sqlcgen.Queries, choice *gen.RunChoice) (*chatSlots, error) {
	if choice == nil {
		choice = t.defaultRun
	}
	var choices []gen.RunChoice
	if choice != nil {
		choices = append(choices, *choice)
	}
	refs, missing := t.refsOfChoices(choices)
	if len(refs) == 0 {
		t.s.logger.WarnContext(ctx, "a run without a task names an account that does not exist", "account", missing)
		return nil, nil
	}
	public, err := q.AnyPublicProjectForLookup(ctx)
	if err != nil {
		return nil, fmt.Errorf("check the projects for public ones: %w", err)
	}
	c := &chatSlots{p: &placement{refs: refs, private: !public}}
	for _, r := range t.runners {
		c.runners = append(c.runners, r)
	}
	return c, nil
}

// take reserves a slot on the best runner, or returns nil when none is free.
// The caller gives the slot back when the start fails.
func (c *chatSlots) take(t *tick) *option {
	opt := t.best(t.optionsOn(c.p, c.runners))
	if opt != nil {
		opt.c.busy++
	}
	return opt
}

// startChoiceOf is what a run records of the option the scheduler took.
func (t *tick) startChoiceOf(opt *option) startChoice {
	return startChoice{
		agentType: opt.agentType, model: opt.model, thinking: opt.thinking, account: opt.account, login: opt.c.login,
		family: t.accounts[opt.account].Family,
	}
}

// startTurn starts the run of a pending turn: it builds the input from the
// stored state, creates the session and the run, marks the turn running and,
// after the commit, sends the start frame. When the frame cannot be sent the
// turn waits again.
func (s *Service) startTurn(ctx context.Context, turnID, initiativeID, runnerID uuid.UUID, choice startChoice) error {
	var start RunStart
	var runID uuid.UUID
	// started is false when the turn ended without a run: there is no frame to send.
	var started bool
	err := s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		if err := holdRunnerForRun(ctx, q, runnerID, s.now()); err != nil {
			return err
		}
		// The lock order is the one of the handlers: initiative, then turn.
		row, err := initiative.Lock(ctx, q, initiativeID)
		if err != nil {
			if isNotFound(err) {
				return errSkip
			}
			return err
		}
		turn, err := q.GetInitiativeTurnForUpdate(ctx, turnID)
		if err != nil {
			return fmt.Errorf("lock turn: %w", err)
		}
		if turn.State != initiative.TurnPending {
			return errSkip
		}
		if initiative.Final(initiative.State(row.State)) {
			detail := "The initiative is " + row.State + "."
			return s.finishTurn(ctx, tx, turn, row.ID, initiative.TurnFailed, &detail, nil)
		}
		inputUntil, err := q.GetClockTimestamp(ctx)
		if err != nil {
			return fmt.Errorf("read the clock: %w", err)
		}
		in, err := s.turnInput(ctx, q, row, turn)
		if err != nil {
			return err
		}
		text, err := brief.BuildTurn(in)
		if errors.Is(err, brief.ErrOverBound) {
			detail := "input over the bound"
			return s.finishTurn(ctx, tx, turn, row.ID, initiative.TurnFailed, &detail, nil)
		}
		if err != nil {
			return err
		}

		sessionID, err := s.turnSession(ctx, tx, row.ID, runnerID, choice)
		if err != nil {
			return err
		}
		next, err := q.NextAttempt(ctx, sessionID)
		if err != nil {
			return fmt.Errorf("next attempt: %w", err)
		}
		account, family := choice.account, choice.family
		full, hash, err := withReleaseRules(text)
		if err != nil {
			return err
		}
		runID, err = q.InsertRun(ctx, sqlcgen.InsertRunParams{
			SessionID: sessionID, Attempt: next.Attempt, Account: &account, Family: &family, Release: s.release, RulesHash: hash,
		})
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
		size := int32(len(full)) //nolint:gosec // At most MaxTurnBytes and the rules.
		if err := q.StartInitiativeTurn(ctx, sqlcgen.StartInitiativeTurnParams{
			ID: turn.ID, RunID: &runID, InputUntil: &inputUntil, BriefBytes: &size,
		}); err != nil {
			return fmt.Errorf("mark turn running: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID})
		tx.Publish(events.Event{Kind: events.KindInitiative, ID: row.ID})
		if obs, ok := s.observer.(TurnObserver); ok {
			n := len(full)
			tx.After(func(context.Context) { obs.TurnBrief(n) })
		}
		if s.observer != nil {
			wait, agentType := max(s.now().Sub(turn.CreatedAt), 0), choice.agentType
			obs := s.observer
			tx.After(func(context.Context) { obs.RunStarted(agentType, wait) })
		}
		start = RunStart{
			RunID: runID, SessionID: sessionID, InitiativeID: row.ID, StepKey: turnStepKey,
			AgentType: choice.agentType, Model: choice.model, Thinking: choice.thinking, Account: choice.account, Login: choice.login, Brief: full,
			TimeoutSeconds: turnTimeout, Cols: terminalCols, Rows: terminalRows, ReadToken: readToken,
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
		return s.turnNotSent(ctx, initiativeID, turnID, runID, "No runner hub is connected.")
	}
	if err := s.hub.StartRun(ctx, runnerID, start); err != nil {
		return s.turnNotSent(ctx, initiativeID, turnID, runID, err.Error())
	}
	return nil
}

func isNotFound(err error) bool {
	var pe *problem.Error
	return errors.As(err, &pe) && pe.Code == gen.NotFound
}

// turnSession returns the alive session of the initiative on the runner, or a
// new one. A session on another runner ends: a turn is a fresh start anywhere.
func (s *Service) turnSession(ctx context.Context, tx *Tx, initiativeID, runnerID uuid.UUID, choice startChoice) (uuid.UUID, error) {
	q := tx.Queries()
	alive, err := q.GetAliveInitiativeSession(ctx, sqlcgen.GetAliveInitiativeSessionParams{InitiativeID: &initiativeID, StepKey: turnStepKey})
	switch {
	case err == nil && alive.RunnerID == runnerID && alive.AgentType == choice.agentType && alive.Account == choice.account && alive.Login == choice.login && alive.Model == choice.model && alive.Thinking == choice.thinking:
		return alive.ID, nil
	case err == nil:
		if err := q.EndSession(ctx, alive.ID); err != nil {
			return uuid.Nil, fmt.Errorf("end session: %w", err)
		}
	case !db.IsNoRows(err):
		return uuid.Nil, fmt.Errorf("load session: %w", err)
	}
	id, err := q.InsertInitiativeSession(ctx, sqlcgen.InsertInitiativeSessionParams{
		InitiativeID: &initiativeID, StepKey: turnStepKey, StepName: turnStepName, RunnerID: runnerID,
		Account: choice.account, Login: choice.login, AgentType: choice.agentType, Model: choice.model, Thinking: choice.thinking,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert session: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindSession, ID: id})
	return id, nil
}

// turnNotSent undoes a run whose start frame could not be sent: the run is
// lost, the session ends and the turn waits again without counting an attempt.
func (s *Service) turnNotSent(ctx context.Context, initiativeID, turnID, runID uuid.UUID, detail string) error {
	s.logger.WarnContext(ctx, "start frame of a turn not sent", "turn_id", turnID, "run_id", runID, "error", detail)
	return s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		d := "The start frame could not be sent."
		if err := tx.endRun(ctx, sqlcgen.EndRunParams{ID: runID, State: "lost", FailureDetail: &d}); err != nil {
			return err
		}
		if err := q.EndSessionOfRunIfUnstarted(ctx, runID); err != nil {
			return fmt.Errorf("end session: %w", err)
		}
		// The lock order is the one of the handlers: initiative, then turn.
		if _, err := initiative.Lock(ctx, q, initiativeID); err != nil && !isNotFound(err) {
			return err
		}
		turn, err := q.GetInitiativeTurnOfRunForUpdate(ctx, &runID)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock turn: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID})
		if turn.State != initiative.TurnRunning {
			return nil
		}
		return s.requeueTurn(ctx, tx, turn, turn.InitiativeID, d, 1)
	})
}

// turnInput reads the bounded input of a turn from the stored state: the core,
// the working state, the decisions that apply and what is newer than the last
// turn that succeeded. The raw rounds and messages are never loaded again.
func (s *Service) turnInput(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Initiative, turn sqlcgen.InitiativeTurn) (brief.TurnInput, error) {
	in := brief.TurnInput{
		Number: row.Number, Title: row.Title, Idea: row.Idea, Trigger: turn.Trigger, WorkingState: row.WorkingState,
	}
	var projects []uuid.UUID
	if row.CurrentVersion != nil {
		v, err := q.GetLatestInitiativeVersion(ctx, row.ID)
		if err != nil {
			return in, fmt.Errorf("load version: %w", err)
		}
		ps, err := q.ListInitiativeVersionProjects(ctx, []uuid.UUID{v.ID})
		if err != nil {
			return in, fmt.Errorf("load projects: %w", err)
		}
		in.ConceptVersion = int(v.Version)
		in.AcceptanceCriteria, in.OutOfScope = v.AcceptanceCriteria, v.OutOfScope
		for _, p := range ps {
			projects = append(projects, p.ProjectID)
			in.ConceptProjects = append(in.ConceptProjects, p.ProjectID.String())
		}
	}
	decisions, err := s.decisions.Applying(ctx, projects)
	if err != nil {
		return in, fmt.Errorf("load decisions: %w", err)
	}
	for _, d := range decisions {
		in.Decisions = append(in.Decisions, brief.TurnDecision{ID: d.ID, Scope: d.Scope, Short: d.Short, Link: d.Link})
	}
	others, err := q.ListInitiativeLookup(ctx, row.ID)
	if err != nil {
		return in, fmt.Errorf("list initiatives: %w", err)
	}
	for _, o := range others {
		in.Others = append(in.Others, brief.TurnInitiative{Number: o.Number, Title: o.Title, State: o.State})
	}
	known, err := q.ListProjectsForLookup(ctx)
	if err != nil {
		return in, fmt.Errorf("list projects: %w", err)
	}
	for _, p := range known {
		in.Projects = append(in.Projects, brief.TurnProject{ID: p.ID.String(), Name: p.Name, RepositoryURL: p.RepositoryUrl})
	}

	// What the last turn that succeeded did not read yet. The wall clock can
	// step back and make new input look read, so the place in the write order
	// decides. Only input from before the upgrade, which has no place, still
	// goes by its time, and only until a turn from after the upgrade succeeded.
	mark, err := q.GetInputMarkOfInitiative(ctx, row.ID)
	if err != nil {
		return in, fmt.Errorf("load the input mark: %w", err)
	}
	unread := func(order int64, at *time.Time) bool {
		return at != nil && (order > mark.InputOrder || order == 0 && mark.InputOrder == 0 && at.After(mark.InputUntil))
	}
	round, err := q.GetLastAnsweredInitiativeRound(ctx, row.ID)
	switch {
	case db.IsNoRows(err):
	case err != nil:
		return in, fmt.Errorf("load round: %w", err)
	case round.VersionID == nil && unread(round.InputOrder, round.AnsweredAt):
		qs, err := q.ListQuestionsAndAnswersOfRound(ctx, round.ID)
		if err != nil {
			return in, fmt.Errorf("load answers: %w", err)
		}
		in.AnswerRound = int(round.Number)
		for _, a := range qs {
			ta := brief.TurnAnswer{Title: a.Title, Body: a.Body, Selected: a.Selected, DecideYourself: a.DecideYourself}
			if a.Answer != nil {
				ta.Answer = *a.Answer
			}
			in.Answers = append(in.Answers, ta)
		}
	case round.VersionID != nil && unread(round.InputOrder, round.ChangeRequestedAt) && round.ChangeRequest != nil:
		in.ChangeRequest = *round.ChangeRequest
	}
	const page = 100
	msgs, err := q.ListInitiativeMessagesSince(ctx, sqlcgen.ListInitiativeMessagesSinceParams{InitiativeID: row.ID, InputOrder: mark.InputOrder, Since: mark.InputUntil, PageSize: page})
	if err != nil {
		return in, fmt.Errorf("load messages: %w", err)
	}
	for _, m := range slices.Backward(msgs) {
		in.Messages = append(in.Messages, brief.TurnMessage{User: m.UserLogin, At: m.CreatedAt, Body: m.Body})
	}
	in.MoreMessages = len(msgs) == page
	return in, nil
}

// finishTurn ends a turn in the state succeeded or failed, ends its session and
// publishes the change. The caller holds the locks of the initiative and the turn.
func (s *Service) finishTurn(ctx context.Context, tx *Tx, turn sqlcgen.InitiativeTurn, initiativeID uuid.UUID, state string, detail, comment *string) error {
	q := tx.Queries()
	if detail != nil {
		d := bound(*detail)
		detail = &d
	}
	if err := q.FinishInitiativeTurn(ctx, sqlcgen.FinishInitiativeTurnParams{ID: turn.ID, State: state, FailureDetail: detail, Comment: comment}); err != nil {
		return fmt.Errorf("finish turn: %w", err)
	}
	if alive, err := q.GetAliveInitiativeSession(ctx, sqlcgen.GetAliveInitiativeSessionParams{InitiativeID: &initiativeID, StepKey: turnStepKey}); err == nil {
		if err := q.EndSession(ctx, alive.ID); err != nil {
			return fmt.Errorf("end session: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindSession, ID: alive.ID})
	} else if !db.IsNoRows(err) {
		return fmt.Errorf("load session: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindInitiative, ID: initiativeID})
	// A trigger that came in meanwhile waits as a pending turn: the next tick starts it.
	tx.After(func(context.Context) { s.Wake() })
	return nil
}

// turnFinished handles the end of the run of a turn. It saves the questions or
// the concept of a valid result and the working state, and ends the turn. A
// failed run repeats once. An invalid result, or a result the initiative does
// not accept any more, fails the turn at once: the same input would give the
// same refusal.
func (r *ReportsHandler) turnFinished(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, fin RunFinished, forced *failure) error {
	s := r.s
	q := tx.Queries()
	runID, initiativeID := run.ID, *run.InitiativeID
	// The lock order is the one of the handlers: initiative, then turn.
	row, err := initiative.Lock(ctx, q, initiativeID)
	if err != nil && !isNotFound(err) {
		return err
	}
	turn, err := q.GetInitiativeTurnOfRunForUpdate(ctx, &runID)
	if db.IsNoRows(err) {
		turn = sqlcgen.InitiativeTurn{}
	} else if err != nil {
		return fmt.Errorf("lock turn: %w", err)
	}
	live := turn.ID != uuid.Nil && turn.State == initiative.TurnRunning && turn.RunID != nil && *turn.RunID == runID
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
	fail := func(detail string) error {
		return s.finishTurn(ctx, tx, turn, initiativeID, initiative.TurnFailed, &detail, nil)
	}

	if fin.Stopped {
		if err := end("stopped", nil, nil); err != nil || !live {
			return err
		}
		return fail("The run was stopped.")
	}
	if !live {
		return end("stopped", nil, &failure{kind: "runner_error", detail: "The turn moved on while the run was alive."})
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
			if err := r.pause(ctx, q, run, fin.UsageLimitUntil); err != nil {
				return err
			}
			tx.Publish(events.Event{Kind: events.KindScheduler})
			// A usage limit counts no failure: the turn starts again after the pause.
			return s.requeueTurn(ctx, tx, turn, initiativeID, f.detail, 1)
		}
		if f.kind != "invalid_result" && turn.Attempts < maxFailures {
			return s.requeueTurn(ctx, tx, turn, initiativeID, f.detail, 0)
		}
		return fail(f.detail)
	}

	result, perr := ParseTurnResult(*fin.Result)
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
	if result.Outcome == "blocked" {
		if err := end("succeeded", &result.Outcome, nil); err != nil {
			return err
		}
		return fail("Blocked: " + result.Comment)
	}

	// Save the round and the working state. A refusal comes before any write.
	body := gen.SaveRound{Questions: result.Questions, Concept: result.Concept}
	if err := initiative.CheckRound(body); err != nil {
		return r.refuseTurn(end, fail, err)
	}
	if err := initiative.SaveRound(ctx, q, row, nil, body); err != nil {
		return r.refuseTurn(end, fail, err)
	}
	if err := q.SetInitiativeWorkingState(ctx, sqlcgen.SetInitiativeWorkingStateParams{ID: initiativeID, WorkingState: result.WorkingState}); err != nil {
		return fmt.Errorf("store working state: %w", err)
	}
	if err := end("succeeded", &result.Outcome, nil); err != nil {
		return err
	}
	comment := result.Comment
	if err := s.finishTurn(ctx, tx, turn, initiativeID, initiative.TurnSucceeded, nil, &comment); err != nil {
		return err
	}
	s.countTurnTokens(ctx, tx, runID)
	return nil
}

// refuseTurn ends the turn of a result the initiative did not accept: the run
// ends as failed with invalid_result and the turn as failed with the reason. An
// error that is not a refusal of the contract is returned for a retry.
func (r *ReportsHandler) refuseTurn(end func(string, *string, *failure) error, fail func(string) error, err error) error {
	var pe *problem.Error
	if !errors.As(err, &pe) {
		return err
	}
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
	if e := end("failed", nil, &failure{kind: "invalid_result", detail: "The initiative did not accept the result: " + detail}); e != nil {
		return e
	}
	return fail("The initiative did not accept the result: " + detail)
}

// requeueTurn puts a turn back to pending after a failed run. The session stays
// alive, so the repeat is attempt 2 of the same session.
func (s *Service) requeueTurn(ctx context.Context, tx *Tx, turn sqlcgen.InitiativeTurn, initiativeID uuid.UUID, detail string, refund int32) error {
	// A newer turn that is pending already is the repeat: it takes the attempts
	// and the running turn goes, as the index allows one pending turn only.
	merged, err := tx.Queries().MergeInitiativeTurnIntoPending(ctx, sqlcgen.MergeInitiativeTurnIntoPendingParams{ID: turn.ID, FailureDetail: &detail, Refund: refund})
	if err != nil {
		return fmt.Errorf("merge turn: %w", err)
	}
	if merged > 0 {
		if err := tx.Queries().DeleteInitiativeTurn(ctx, turn.ID); err != nil {
			return fmt.Errorf("delete merged turn: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindInitiative, ID: initiativeID})
		tx.After(func(context.Context) { s.Wake() })
		return nil
	}
	if err := tx.Queries().RequeueInitiativeTurn(ctx, sqlcgen.RequeueInitiativeTurnParams{ID: turn.ID, FailureDetail: &detail, Refund: refund}); err != nil {
		return fmt.Errorf("requeue turn: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindInitiative, ID: initiativeID})
	tx.After(func(context.Context) { s.Wake() })
	return nil
}

// loseTurnRun ends the run of a turn that was lost. A lost runner fails the
// turn. A run that never started repeats like a failed run.
func (s *Service) loseTurnRun(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, detail string, noRepeat bool) error {
	q := tx.Queries()
	initiativeID := *run.InitiativeID
	d := detail
	if err := tx.endRun(ctx, sqlcgen.EndRunParams{ID: run.ID, State: "lost", FailureDetail: &d}); err != nil {
		return err
	}
	tx.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	if _, err := initiative.Lock(ctx, q, initiativeID); err != nil {
		if isNotFound(err) {
			return nil
		}
		return err
	}
	runID := run.ID
	turn, err := q.GetInitiativeTurnOfRunForUpdate(ctx, &runID)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock turn: %w", err)
	}
	if turn.State != initiative.TurnRunning {
		return nil
	}
	if !noRepeat && turn.Attempts < maxFailures {
		return s.requeueTurn(ctx, tx, turn, initiativeID, detail, 0)
	}
	return s.finishTurn(ctx, tx, turn, initiativeID, initiative.TurnFailed, &detail, nil)
}

// countTurnTokens feeds the token counters of the metrics with the usage of
// the run of a turn, once the run ended.
func (s *Service) countTurnTokens(ctx context.Context, tx *Tx, runID uuid.UUID) {
	obs, ok := s.observer.(TurnObserver)
	if !ok {
		return
	}
	run, err := tx.Queries().GetRun(ctx, runID)
	if err != nil || run.UsageInputTokens == nil {
		return
	}
	n := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	in, out, cache := n(run.UsageInputTokens), n(run.UsageOutputTokens), n(run.UsageCacheReadTokens)
	tx.After(func(context.Context) { obs.TurnTokens(in, out, cache) })
}

// refusedTurn puts the turn of a run the runner refused back in the queue. The
// refusal is no failure of the turn: the attempt is given back.
func (s *Service) refusedTurn(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, detail string) error {
	initiativeID := *run.InitiativeID
	tx.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	if _, err := initiative.Lock(ctx, tx.Queries(), initiativeID); err != nil {
		if isNotFound(err) {
			return nil
		}
		return err
	}
	runID := run.ID
	turn, err := tx.Queries().GetInitiativeTurnOfRunForUpdate(ctx, &runID)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock turn: %w", err)
	}
	if turn.State != initiative.TurnRunning {
		return nil
	}
	return s.requeueTurn(ctx, tx, turn, initiativeID, detail, 1)
}
