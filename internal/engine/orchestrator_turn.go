// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/token"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// A turn of the built-in orchestrator is a session of the step orchestrator. It
// never resumes: its input is built from the stored state. The engine places and
// ends its runs, and Turns knows what they read and write.
const (
	orchestratorStepKey  = "orchestrator"
	orchestratorStepName = "Orchestrator"
	// How long a run of each stage may take.
	sortStageTimeout   = 600
	decideStageTimeout = 1800
)

// TurnPlan is the input of a turn that is about to start.
type TurnPlan struct {
	Stage gen.OrchestratorTurnStage
	// Take holds the events the turn takes. What does not fit into the brief
	// stays open for the next turn.
	Take []uuid.UUID
	// Brief writes the text of the run. readAccess says whether the run gets a
	// token to read windkraft, localFiles whether its runner downloads Files.
	Brief func(readAccess, localFiles bool) (string, error)
	// Files are the files of the new messages the turn takes.
	Files []RunFile
}

// Turns knows the content of the turns of the built-in orchestrator. The
// package of the orchestrator provides it: the engine does not import it.
type Turns interface {
	// Plan builds the input of the open turn, or of the next one when turn is
	// nil.
	Plan(ctx context.Context, q *sqlcgen.Queries, turn *sqlcgen.OrchestratorTurn) (TurnPlan, error)
	// Store checks the result of a run and stores it, the state of the turn
	// included. It returns an *InvalidResult for one the rules refuse and then
	// writes nothing. A result that hands over to the strong model returns
	// decide.
	Store(ctx context.Context, tx *Tx, turn sqlcgen.OrchestratorTurn, result string) (decide bool, err error)
	// PerformTurn performs the stored actions of a turn and ends it.
	PerformTurn(ctx context.Context, turnID uuid.UUID) error
	// Watch writes the events of the checks that find what no change reports.
	Watch(ctx context.Context, slow bool) error
}

// InvalidResult says why the result of a turn is refused, without quoting it.
type InvalidResult struct{ Detail string }

func (e *InvalidResult) Error() string { return e.Detail }

// OrchestratorObserver is the part of an Observer that counts the turns of the
// orchestrator. An observer that does not implement it counts nothing.
type OrchestratorObserver interface {
	// OrchestratorTurnStarted is called when a run of a turn starts, with the
	// size of its input.
	OrchestratorTurnStarted(stage string, bytes int)
	// OrchestratorTurnEnded is called when a turn ended: done, failed or
	// dropped. source says whether it was built in or a delivery outside.
	OrchestratorTurnEnded(stage, source, end string)
	// OrchestratorTokens is called with the tokens of a run of a turn.
	OrchestratorTokens(input, output, cacheRead int64)
}

// SetTurns sets what knows the content of the turns. Without it no turn starts.
// Call it before the scheduler runs.
func (s *Service) SetTurns(t Turns) { s.turns = t }

// watchInterval is how often the checks that read a lot run.
const watchInterval = time.Minute

// watchOrchestrator runs the checks and performs what a turn left to do, also
// after a restart and while the scheduler is paused.
func (s *Service) watchOrchestrator(ctx context.Context) error {
	if s.turns == nil {
		return nil
	}
	q := sqlcgen.New(s.pool)
	o, err := q.GetOrchestrator(ctx)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the orchestrator: %w", err)
	}
	if o.Mode == string(gen.ModeOff) {
		return nil
	}
	slow := s.now().Sub(s.watched) >= watchInterval
	if slow {
		s.watched = s.now()
	}
	var errs []error
	if err := s.turns.Watch(ctx, slow); err != nil {
		errs = append(errs, err)
	}
	if o.Mode != string(gen.ModeBuiltIn) {
		return errors.Join(errs...)
	}
	if err := s.checkDailyLimit(ctx, q, o.NotReactingCause); err != nil {
		errs = append(errs, err)
	}
	turn, err := q.GetOpenTurn(ctx)
	switch {
	case db.IsNoRows(err):
	case err != nil:
		errs = append(errs, fmt.Errorf("read the open turn: %w", err))
	case turn.State == string(gen.TurnPerforming):
		if err := s.turns.PerformTurn(ctx, turn.ID); err != nil {
			errs = append(errs, fmt.Errorf("perform turn %s: %w", turn.ID, err))
		}
	}
	return errors.Join(errs...)
}

// DayStart is the start of the UTC day of a time, when the daily limit of the
// turns counts anew.
func DayStart(t time.Time) time.Time { return t.UTC().Truncate(24 * time.Hour) }

// DailyLimitReached reports whether the reported cost of the turns of today
// reached the daily limit.
func (s *Service) DailyLimitReached(ctx context.Context, q *sqlcgen.Queries) (bool, error) {
	set, err := q.GetOrchestratorTurnSettings(ctx)
	if db.IsNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the orchestrator: %w", err)
	}
	if set.DailyLimitMicros == nil {
		return false, nil
	}
	spent, err := q.SumTurnCost(ctx, DayStart(s.now()))
	if err != nil {
		return false, fmt.Errorf("sum the cost of the turns: %w", err)
	}
	return spent >= *set.DailyLimitMicros, nil
}

func (s *Service) checkDailyLimit(ctx context.Context, q *sqlcgen.Queries, cause *string) error {
	reached, err := s.DailyLimitReached(ctx, q)
	if err != nil {
		return err
	}
	handedOver := cause != nil && *cause == string(gen.CauseDailyLimit)
	// Another cause stays as it is while the limit is reached.
	if reached == handedOver || (reached && cause != nil) {
		return nil
	}
	return s.Do(ctx, func(tx *Tx) error { return tx.DailyLimit(ctx, reached) })
}

// placeOrchestrator starts the open turn, or a new one when an event is due, on
// a runner that offers the provider of the choice of its stage.
func (t *tick) placeOrchestrator(ctx context.Context, q *sqlcgen.Queries) error {
	s := t.s
	if s.turns == nil {
		return nil
	}
	o, err := q.GetOrchestrator(ctx)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the orchestrator: %w", err)
	}
	if o.Mode != string(gen.ModeBuiltIn) {
		return nil
	}
	var open *sqlcgen.OrchestratorTurn
	turn, err := q.GetOpenTurn(ctx)
	switch {
	case db.IsNoRows(err):
		due, err := q.HasDueEvent(ctx, s.now())
		if err != nil || !due {
			return err
		}
	case err != nil:
		return fmt.Errorf("read the open turn: %w", err)
	case turn.State != string(gen.TurnWaiting):
		return nil
	default:
		open = &turn
	}
	if reached, err := s.DailyLimitReached(ctx, q); err != nil || reached {
		return err
	}
	plan, err := s.turns.Plan(ctx, q, open)
	if err != nil {
		return fmt.Errorf("plan the turn: %w", err)
	}
	set, err := q.GetOrchestratorTurnSettings(ctx)
	if err != nil {
		return fmt.Errorf("read the orchestrator: %w", err)
	}
	raw := set.DecideRun
	if plan.Stage == gen.StageSort {
		raw = set.SortRun
	}
	choice, err := workflow.ChoiceFromJSON(raw)
	if err != nil {
		return err
	}
	c, err := t.chatSlots(ctx, q, choice)
	if err != nil || c == nil {
		return err
	}
	opt := c.take(t)
	if opt == nil {
		return nil // No runner has a free slot and an eligible account now.
	}
	if err := s.startOrchestratorTurn(ctx, plan.Stage, opt.r.id, t.startChoiceOf(opt), t.settings); err != nil {
		opt.c.busy--
		return fmt.Errorf("start a turn of the orchestrator: %w", err)
	}
	return nil
}

// startOrchestratorTurn starts the run of a turn: it takes the events, builds
// the input, creates the session and the run and, after the commit, sends the
// start frame.
func (s *Service) startOrchestratorTurn(ctx context.Context, stage gen.OrchestratorTurnStage, runnerID uuid.UUID, choice startChoice, seen sqlcgen.Setting) error {
	var start RunStart
	var turnID, runID uuid.UUID
	err := s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		if err := holdRunnerForRun(ctx, q, runnerID, s.now()); err != nil {
			return err
		}
		if err := holdSettings(ctx, q, seen); err != nil {
			return err
		}
		// Held, so the mode cannot change while the turn starts.
		o, err := q.GetOrchestratorForShare(ctx)
		if err != nil {
			return fmt.Errorf("read the orchestrator: %w", err)
		}
		if o.Mode != string(gen.ModeBuiltIn) {
			return errSkip
		}
		var open *sqlcgen.OrchestratorTurn
		turn, err := q.GetOpenTurnForUpdate(ctx)
		switch {
		case db.IsNoRows(err):
		case err != nil:
			return fmt.Errorf("lock the open turn: %w", err)
		case turn.State != string(gen.TurnWaiting):
			return errSkip
		default:
			open = &turn
		}
		plan, err := s.turns.Plan(ctx, q, open)
		if err != nil {
			return fmt.Errorf("plan the turn: %w", err)
		}
		// What arrived meanwhile needs another choice: the next tick takes it.
		if plan.Stage != stage {
			return errSkip
		}
		var since time.Time
		if open == nil {
			if len(plan.Take) == 0 {
				return errSkip
			}
			if since, err = q.EventsWaitSince(ctx, sqlcgen.EventsWaitSinceParams{Now: s.now(), Ids: plan.Take}); err != nil {
				return fmt.Errorf("read since when the events wait: %w", err)
			}
			if turnID, err = q.InsertOrchestratorTurn(ctx, string(stage)); err != nil {
				return fmt.Errorf("insert turn: %w", err)
			}
		} else {
			turnID, since = open.ID, open.UpdatedAt
		}
		if err := q.TakeEvents(ctx, sqlcgen.TakeEventsParams{TurnID: &turnID, Ids: plan.Take}); err != nil {
			return fmt.Errorf("take the events: %w", err)
		}
		access, err := q.GetRunnerReadAccess(ctx, runnerID)
		if err != nil {
			return fmt.Errorf("load read access of the runner: %w", err)
		}
		localFiles := s.downloadsFiles(runnerID)
		text, err := plan.Brief(access, localFiles)
		if err != nil {
			return err
		}
		full, hash, err := withReleaseRules(text)
		if err != nil {
			return err
		}
		sessionID, err := s.orchestratorSession(ctx, tx, turnID, runnerID, choice)
		if err != nil {
			return err
		}
		next, err := q.NextAttempt(ctx, sessionID)
		if err != nil {
			return fmt.Errorf("next attempt: %w", err)
		}
		account, family := choice.account, choice.family
		runID, err = q.InsertRun(ctx, sqlcgen.InsertRunParams{
			SessionID: sessionID, Attempt: next.Attempt, Account: &account, Family: &family, Release: s.release, RulesHash: hash,
		})
		if err != nil {
			return fmt.Errorf("insert run: %w", err)
		}
		readToken := ""
		if access {
			tok, hash, err := token.GenerateRead()
			if err != nil {
				return fmt.Errorf("make read token: %w", err)
			}
			if err := q.SetRunReadToken(ctx, sqlcgen.SetRunReadTokenParams{RunID: runID, Hash: hash}); err != nil {
				return fmt.Errorf("store read token: %w", err)
			}
			readToken = tok
		}
		size := int32(len(full)) //nolint:gosec // The brief is bounded.
		if err := q.StartOrchestratorTurn(ctx, sqlcgen.StartOrchestratorTurnParams{ID: turnID, Stage: string(stage), RunID: &runID, BriefBytes: &size}); err != nil {
			return fmt.Errorf("mark turn running: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID})
		tx.publishTurn(turnID)
		if obs, ok := s.observer.(OrchestratorObserver); ok {
			n := len(full)
			tx.After(func(context.Context) { obs.OrchestratorTurnStarted(string(stage), n) })
		}
		if s.observer != nil {
			obs, agentType, wait := s.observer, choice.agentType, max(s.now().Sub(since), 0)
			tx.After(func(context.Context) { obs.RunStarted(agentType, wait) })
		}
		timeout := decideStageTimeout
		if stage == gen.StageSort {
			timeout = sortStageTimeout
		}
		start = RunStart{
			RunID: runID, SessionID: sessionID, TurnID: turnID, StepKey: orchestratorStepKey,
			AgentType: choice.agentType, Model: choice.model, Thinking: choice.thinking, Account: choice.account, Login: choice.login, Brief: full,
			TimeoutSeconds: timeout, Cols: terminalCols, Rows: terminalRows, ReadToken: readToken,
		}
		if localFiles {
			start.Files = plan.Files
		}
		return nil
	})
	if err == errSkip { //nolint:errorlint // The sentinel is returned as it is.
		return nil
	}
	if err != nil {
		return err
	}
	if s.hub == nil {
		return s.turnRunNotSent(ctx, runID, "No runner hub is connected.")
	}
	if err := s.hub.StartRun(ctx, runnerID, start); err != nil {
		return s.turnRunNotSent(ctx, runID, err.Error())
	}
	return nil
}

// downloadsFiles reports whether the runner takes the files of a start.
func (s *Service) downloadsFiles(runnerID uuid.UUID) bool {
	if s.hub == nil {
		return false
	}
	return slices.ContainsFunc(s.hub.Connected(), func(r ConnectedRunner) bool { return r.ID == runnerID && r.Files })
}

func (t *Tx) publishTurn(turnID uuid.UUID) {
	t.Publish(events.Event{Kind: events.KindOrchestrator, ID: turnID})
}

// orchestratorSession returns the alive session of the turn on the runner, or a
// new one. A session with another choice ends: a run is a fresh start anywhere.
func (s *Service) orchestratorSession(ctx context.Context, tx *Tx, turnID, runnerID uuid.UUID, choice startChoice) (uuid.UUID, error) {
	q := tx.Queries()
	alive, err := q.GetAliveTurnSession(ctx, sqlcgen.GetAliveTurnSessionParams{TurnID: &turnID, StepKey: orchestratorStepKey})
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
	id, err := q.InsertOrchestratorTurnSession(ctx, sqlcgen.InsertOrchestratorTurnSessionParams{
		TurnID: &turnID, StepKey: orchestratorStepKey, StepName: orchestratorStepName, RunnerID: runnerID,
		Account: choice.account, Login: choice.login, AgentType: choice.agentType, Model: choice.model, Thinking: choice.thinking,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert session: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindSession, ID: id})
	return id, nil
}

// endTurnSession ends the session of a turn that ended.
func (t *Tx) endTurnSession(ctx context.Context, turnID uuid.UUID) error {
	alive, err := t.q.GetAliveTurnSession(ctx, sqlcgen.GetAliveTurnSessionParams{TurnID: &turnID, StepKey: orchestratorStepKey})
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load session: %w", err)
	}
	if err := t.q.EndSession(ctx, alive.ID); err != nil {
		return fmt.Errorf("end session: %w", err)
	}
	t.Publish(events.Event{Kind: events.KindSession, ID: alive.ID})
	return nil
}

// turnRunNotSent undoes a run whose start frame could not be sent: the run is
// lost and the turn waits again without counting an attempt.
func (s *Service) turnRunNotSent(ctx context.Context, runID uuid.UUID, detail string) error {
	s.logger.WarnContext(ctx, "start frame of a turn of the orchestrator not sent", "run_id", runID, "error", detail)
	return s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		d, err := tx.endUnsentRun(ctx, runID)
		if err != nil {
			return err
		}
		if err := q.EndSessionOfRunIfUnstarted(ctx, runID); err != nil {
			return fmt.Errorf("end session: %w", err)
		}
		return s.requeueOfRun(ctx, tx, runID, d)
	})
}

// liveTurn locks the turn of a run. live says that the turn still waits for
// this run.
func (t *Tx) liveTurn(ctx context.Context, runID uuid.UUID) (turn sqlcgen.OrchestratorTurn, live bool, err error) {
	turn, err = t.q.GetTurnOfRunForUpdate(ctx, &runID)
	if db.IsNoRows(err) {
		return turn, false, nil
	}
	if err != nil {
		return turn, false, fmt.Errorf("lock turn: %w", err)
	}
	return turn, turn.State == string(gen.TurnRunning), nil
}

// requeueOfRun puts the turn of a run that never ran back, and gives the
// attempt back.
func (s *Service) requeueOfRun(ctx context.Context, tx *Tx, runID uuid.UUID, detail string) error {
	tx.Publish(events.Event{Kind: events.KindRun, ID: runID})
	turn, live, err := tx.liveTurn(ctx, runID)
	if err != nil || !live {
		return err
	}
	return s.requeueOrchestratorTurn(ctx, tx, turn, turn.Stage, detail, 1, turn.Interruptions)
}

// requeueOrchestratorTurn puts a turn back to waiting. It keeps its events.
func (s *Service) requeueOrchestratorTurn(ctx context.Context, tx *Tx, turn sqlcgen.OrchestratorTurn, stage, detail string, refund, interruptions int32) error {
	var d *string
	if detail != "" {
		v := boundDetail(detail)
		d = &v
	}
	if err := tx.q.RequeueOrchestratorTurn(ctx, sqlcgen.RequeueOrchestratorTurnParams{ID: turn.ID, Stage: stage, FailureDetail: d, Refund: refund, Interruptions: interruptions}); err != nil {
		return fmt.Errorf("requeue turn: %w", err)
	}
	tx.publishTurn(turn.ID)
	tx.After(func(context.Context) { s.Wake() })
	return nil
}

// failOrchestratorTurn ends a turn as failed. Its events open again and start
// nothing, and the failure counts for the hand-over of the items.
func (s *Service) failOrchestratorTurn(ctx context.Context, tx *Tx, turn sqlcgen.OrchestratorTurn, detail string) error {
	q := tx.Queries()
	d := boundDetail(detail)
	if err := q.FinishOrchestratorTurn(ctx, sqlcgen.FinishOrchestratorTurnParams{ID: turn.ID, State: string(gen.TurnFailed), FailureDetail: &d}); err != nil {
		return fmt.Errorf("fail turn: %w", err)
	}
	if err := q.ReopenTurnEvents(ctx, &turn.ID); err != nil {
		return fmt.Errorf("reopen the events: %w", err)
	}
	if err := tx.endTurnSession(ctx, turn.ID); err != nil {
		return err
	}
	tx.publishTurn(turn.ID)
	tx.observeTurnEnd(turn.Stage, turn.Source, gen.TurnFailed)
	tx.After(func(context.Context) { s.Wake() })
	return tx.TurnEnded(ctx, false)
}

func (t *Tx) observeTurnEnd(stage, source string, end gen.OrchestratorTurnState) {
	if obs, ok := t.s.observer.(OrchestratorObserver); ok {
		t.After(func(context.Context) { obs.OrchestratorTurnEnded(stage, source, string(end)) })
	}
}

// FinishTurnActions ends a turn whose actions are all performed.
func (t *Tx) FinishTurnActions(ctx context.Context, turnID uuid.UUID) error {
	turn, err := t.q.GetOrchestratorTurnForUpdate(ctx, turnID)
	if err != nil {
		return fmt.Errorf("lock turn: %w", err)
	}
	if turn.State != string(gen.TurnPerforming) {
		return nil
	}
	if err := t.q.FinishOrchestratorTurn(ctx, sqlcgen.FinishOrchestratorTurnParams{ID: turnID, State: string(gen.TurnDone)}); err != nil {
		return fmt.Errorf("finish turn: %w", err)
	}
	t.publishTurn(turnID)
	t.observeTurnEnd(turn.Stage, turn.Source, gen.TurnDone)
	t.After(func(context.Context) { t.s.Wake() })
	return nil
}

// orchestratorFinished handles the end of the run of a turn. A valid result is
// stored in this transaction. A failed run or an invalid result repeats once.
func (r *ReportsHandler) orchestratorFinished(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, fin RunFinished, forced *failure) error {
	s := r.s
	q := tx.Queries()
	runID := run.ID
	// The lock order is the one of a change of the mode: orchestrator, then turn.
	if _, _, err := tx.lockOrchestrator(ctx); err != nil {
		return err
	}
	turn, live, err := tx.liveTurn(ctx, runID)
	if err != nil {
		return err
	}
	live = live && turn.RunID != nil && *turn.RunID == runID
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
	if fin.Stopped {
		if err := end("stopped", nil, nil); err != nil || !live {
			return err
		}
		return s.failOrchestratorTurn(ctx, tx, turn, "The run was stopped.")
	}
	if !live {
		return end("stopped", nil, &failure{kind: "runner_error", detail: "The turn moved on while the run was alive."})
	}

	again := func(detail string) error {
		if turn.Attempts < maxFailures {
			return s.requeueOrchestratorTurn(ctx, tx, turn, turn.Stage, detail, 0, 0)
		}
		return s.failOrchestratorTurn(ctx, tx, turn, detail)
	}
	if forced == nil && interrupted(fin) {
		detail := interruptionDetail(fin)
		if err := end("lost", nil, &failure{detail: detail}); err != nil {
			return err
		}
		s.countOrchestratorTokens(ctx, tx, runID)
		return s.interruptedTurn(ctx, tx, turn, detail)
	}
	f := classify(fin)
	if forced != nil {
		f = forced
	}
	if f != nil {
		if err := end("failed", nil, f); err != nil {
			return err
		}
		s.countOrchestratorTokens(ctx, tx, runID)
		if f.usageLimit {
			if err := r.pause(ctx, q, run, fin.UsageLimitUntil); err != nil {
				return err
			}
			tx.Publish(events.Event{Kind: events.KindScheduler})
			// A usage limit counts no failure: the turn starts again after the pause.
			return s.requeueOrchestratorTurn(ctx, tx, turn, turn.Stage, f.detail, 1, 0)
		}
		return again(f.detail)
	}

	decide, err := s.turns.Store(ctx, tx, turn, *fin.Result)
	var invalid *InvalidResult
	if errors.As(err, &invalid) {
		if err := end("failed", nil, &failure{kind: "invalid_result", detail: invalid.Detail}); err != nil {
			return err
		}
		s.countOrchestratorTokens(ctx, tx, runID)
		return again(invalid.Detail)
	}
	if err != nil {
		return err
	}
	outcome := string(gen.OutcomeDone)
	if decide {
		outcome = string(gen.OutcomeDecide)
	}
	after, err := q.GetOrchestratorTurn(ctx, turn.ID)
	if err != nil {
		return fmt.Errorf("read turn: %w", err)
	}
	if after.State == string(gen.TurnFailed) {
		outcome = string(gen.OutcomeBlocked)
	}
	if err := end("succeeded", &outcome, nil); err != nil {
		return err
	}
	s.countOrchestratorTokens(ctx, tx, runID)
	switch {
	case decide:
		if err := tx.endTurnSession(ctx, turn.ID); err != nil {
			return err
		}
		// The same input goes to the strong model at once, with its own repeat.
		return s.requeueOrchestratorTurn(ctx, tx, turn, string(gen.StageDecide), "", turn.Attempts, 0)
	case after.State == string(gen.TurnFailed):
		return s.failOrchestratorTurn(ctx, tx, turn, "Blocked: "+deref(after.Comment))
	}
	if err := tx.endTurnSession(ctx, turn.ID); err != nil {
		return err
	}
	tx.publishTurn(turn.ID)
	tx.After(func(context.Context) { s.Wake() })
	return tx.TurnEnded(ctx, true)
}

func (s *Service) countOrchestratorTokens(ctx context.Context, tx *Tx, runID uuid.UUID) {
	obs, ok := s.observer.(OrchestratorObserver)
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
	tx.After(func(context.Context) { obs.OrchestratorTokens(in, out, cache) })
}

// loseOrchestratorRun ends the lost run of a turn. A runner that stayed away
// fails the turn. A run the runner does not list was interrupted, and a run that
// never started repeats like a failed run.
func (s *Service) loseOrchestratorRun(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, detail string, loss Loss) error {
	d := detail
	if err := tx.endRun(ctx, sqlcgen.EndRunParams{ID: run.ID, State: "lost", FailureDetail: &d}); err != nil {
		return err
	}
	tx.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	if _, _, err := tx.lockOrchestrator(ctx); err != nil {
		return err
	}
	turn, live, err := tx.liveTurn(ctx, run.ID)
	if err != nil || !live {
		return err
	}
	if loss == LossNotReported {
		return s.interruptedTurn(ctx, tx, turn, detail)
	}
	if loss != LossRunnerAway && turn.Attempts < maxFailures {
		return s.requeueOrchestratorTurn(ctx, tx, turn, turn.Stage, detail, 0, 0)
	}
	return s.failOrchestratorTurn(ctx, tx, turn, detail)
}

// interruptedTurn repeats the turn of a run that ended with its runner. It
// counts no attempt, and the third in a row fails the turn.
func (s *Service) interruptedTurn(ctx context.Context, tx *Tx, turn sqlcgen.OrchestratorTurn, detail string) error {
	if n := turn.Interruptions + 1; n >= maxInterruptions {
		return s.failOrchestratorTurn(ctx, tx, turn, interruptedTooOften(n, detail))
	}
	return s.requeueOrchestratorTurn(ctx, tx, turn, turn.Stage, detail, 1, turn.Interruptions+1)
}

// EndTurns ends what belongs to the orchestrator of before when the mode
// changes: the open events, the times, the running turn and the actions it did
// not perform yet. The row of the orchestrator must be locked.
func (t *Tx) EndTurns(ctx context.Context) error {
	// A wait of the mode before is not the newest one of the next.
	if err := t.q.ClearOrchestratorWait(ctx); err != nil {
		return fmt.Errorf("forget the wait: %w", err)
	}
	if err := t.q.DropEvents(ctx); err != nil {
		return fmt.Errorf("drop the events: %w", err)
	}
	if err := t.q.DropTimes(ctx); err != nil {
		return fmt.Errorf("drop the times: %w", err)
	}
	if err := t.q.DropPendingActions(ctx, "The mode of the orchestrator changed before the action was performed."); err != nil {
		return fmt.Errorf("drop the actions: %w", err)
	}
	turn, err := t.q.GetOpenTurnForUpdate(ctx)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock the open turn: %w", err)
	}
	detail := "The mode of the orchestrator changed."
	if err := t.q.FinishOrchestratorTurn(ctx, sqlcgen.FinishOrchestratorTurnParams{ID: turn.ID, State: string(gen.TurnDropped), FailureDetail: &detail}); err != nil {
		return fmt.Errorf("drop the turn: %w", err)
	}
	if err := t.endTurnSession(ctx, turn.ID); err != nil {
		return err
	}
	t.publishTurn(turn.ID)
	t.observeTurnEnd(turn.Stage, turn.Source, gen.TurnDropped)
	if turn.State != string(gen.TurnRunning) || turn.RunID == nil {
		return nil
	}
	send, err := t.StopRun(ctx, *turn.RunID)
	if isInvalidState(err) {
		return nil
	}
	if err != nil {
		return err
	}
	t.After(func(ctx context.Context) {
		if err := send(ctx); err != nil {
			t.s.logger.WarnContext(ctx, "stop the run of a dropped turn", "run_id", *turn.RunID, "error", err)
		}
	})
	return nil
}

// endOldRun closes the run of a sorting or of a turn of a chat that was live
// during the upgrade.
// Nothing else happens: no code performs its result any more.
func (t *Tx) endOldRun(ctx context.Context, run sqlcgen.GetRunForUpdateRow, state, detail string) error {
	d := bound(detail)
	if err := t.endRun(ctx, sqlcgen.EndRunParams{ID: run.ID, State: state, FailureDetail: &d}); err != nil {
		return err
	}
	if err := t.q.EndSession(ctx, run.SessionID); err != nil {
		return fmt.Errorf("end session: %w", err)
	}
	t.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	return nil
}

// chatSlots is where the short runs without a task are placed: the turns of the
// orchestrator and the runs of an opinion round.
type chatSlots struct {
	p       *placement
	runners []*runnerState
}

// chatSlots returns the places for a run of a choice, else of the default of
// the installation, else of any provider. It returns nil when the choice names
// an account that does not exist. The brief of such a run may tell the agent to
// read the repositories of the projects, so it counts as a run of a private
// project only when no project is public: with one public project, an account
// without public_projects is not eligible.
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
