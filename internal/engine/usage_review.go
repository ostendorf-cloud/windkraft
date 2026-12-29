// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// A usage review is one run without a task that reads numbers the server
// computed and names wastes. Its session belongs to the review: the run counts
// in usage and budgets and moves no task. Every change of a review locks its
// row first and then its session.
const (
	usageReviewStepKey  = "usage_review"
	usageReviewStepName = "Usage review"
	// usageReviewTimeout is how long one run of a review may run.
	usageReviewTimeout = 900
	// usageReviewWait is how long a review waits for a run before it fails.
	usageReviewWait = 24 * time.Hour
	// usageReviewBuildTimeout bounds the computing of the numbers.
	usageReviewBuildTimeout = 30 * time.Second
	// UsageReviewRange is the range of a weekly review and of a request that
	// names none.
	UsageReviewRange = 7 * 24 * time.Hour
)

// UsageInput computes the numbers a review reads. The package of the reviews
// provides it: the engine does not import it.
type UsageInput interface {
	Numbers(ctx context.Context, from, to time.Time) (gen.UsageReviewNumbers, error)
}

// SetUsageInput sets what computes the numbers of a review. Without it no
// review starts. Call it before the scheduler runs.
func (s *Service) SetUsageInput(u UsageInput) { s.usageInput = u }

// RequestUsageReview stores a review somebody asked for, in the transaction of
// the caller. It answers a conflict while a review waits or runs.
func (s *Service) RequestUsageReview(ctx context.Context, tx *Tx, userID uuid.UUID, from, to time.Time) (uuid.UUID, error) {
	id, err := tx.Queries().InsertUsageReview(ctx, sqlcgen.InsertUsageReviewParams{
		RequestedByUserID: &userID, RangeStart: from, RangeEnd: to, WaitingSince: s.now(),
	})
	if db.IsNoRows(err) {
		return uuid.Nil, problem.Conflict("A usage review waits or runs")
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert the usage review: %w", err)
	}
	PublishUsageReview(tx, id)
	tx.After(func(context.Context) { s.Wake() })
	return id, nil
}

// PublishUsageReview says that a usage review changed.
func PublishUsageReview(tx *Tx, id uuid.UUID) {
	tx.Publish(events.Event{Kind: events.KindUsageReview, ID: id})
}

// weeklyDue is the latest Monday 06:00 UTC at or before now.
func weeklyDue(now time.Time) time.Time {
	now = now.UTC()
	monday := time.Date(now.Year(), now.Month(), now.Day(), 6, 0, 0, 0, time.UTC).AddDate(0, 0, -((int(now.Weekday()) + 6) % 7))
	if monday.After(now) {
		monday = monday.AddDate(0, 0, -7)
	}
	return monday
}

// scheduleUsageReview creates the weekly review of the latest due time, when
// the weekly review was on at that time and the week has none yet. While
// another review is open it waits for a later tick.
func (t *tick) scheduleUsageReview(ctx context.Context, q *sqlcgen.Queries) error {
	set, err := q.GetUsageReviewSettings(ctx)
	if err != nil {
		return fmt.Errorf("read the setting of the usage review: %w", err)
	}
	due := weeklyDue(t.now)
	if set.UsageReviewSince == nil || due.Before(*set.UsageReviewSince) {
		return nil
	}
	exists, err := q.HasUsageReviewFor(ctx, due)
	if err != nil || exists {
		return err
	}
	return t.s.Do(ctx, func(tx *Tx) error {
		id, err := tx.Queries().InsertUsageReview(ctx, sqlcgen.InsertUsageReviewParams{
			ScheduledFor: &due, RangeStart: due.Add(-UsageReviewRange), RangeEnd: due, WaitingSince: t.now,
		})
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("insert the weekly usage review: %w", err)
		}
		PublishUsageReview(tx, id)
		return nil
	})
}

// placeUsageReview starts the waiting review on a runner with a free slot and
// an account that may take the run. It runs after the tasks, the turns and the
// rounds, so they get the slots first. With the first slot it computes the
// numbers. A range without an ended run is done at once.
func (t *tick) placeUsageReview(ctx context.Context, q *sqlcgen.Queries) error {
	s := t.s
	if s.usageInput == nil {
		return nil
	}
	review, err := q.GetOpenUsageReview(ctx)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the open usage review: %w", err)
	}
	if review.State != string(gen.ReviewWaiting) {
		return nil
	}
	set, err := q.GetUsageReviewSettings(ctx)
	if err != nil {
		return fmt.Errorf("read the setting of the usage review: %w", err)
	}
	choice, err := workflow.ChoiceFromJSON(set.UsageReviewRun)
	if err != nil {
		return err
	}
	slots, err := t.chatSlots(ctx, q, choice)
	if err != nil {
		return err
	}
	var opt *option
	if slots != nil {
		opt = slots.take(t)
	}
	if opt == nil {
		if t.now.Sub(review.WaitingSince) < usageReviewWait {
			return nil
		}
		return s.endWaitingUsageReview(ctx, review.ID, gen.ReviewFailed, "No account could take the run for 24 hours.")
	}
	if review.Numbers == nil {
		started, err := t.computeUsageNumbers(ctx, review)
		if err != nil || !started {
			opt.c.busy--
			return err
		}
	}
	if err := s.startUsageReview(ctx, review.ID, opt.r.id, t.startChoiceOf(opt)); err != nil {
		opt.c.busy--
		return fmt.Errorf("start the usage review: %w", err)
	}
	return nil
}

// computeUsageNumbers stores the numbers of a review and reports whether it
// needs a run. An error fails the review, so that a tick does not repeat it.
func (t *tick) computeUsageNumbers(ctx context.Context, review sqlcgen.UsageReview) (bool, error) {
	s := t.s
	bounded, cancel := context.WithTimeout(ctx, usageReviewBuildTimeout)
	defer cancel()
	numbers, err := s.usageInput.Numbers(bounded, review.RangeStart, review.RangeEnd)
	var raw []byte
	if err == nil {
		raw, err = EncodeUsageNumbers(numbers)
	}
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		s.logger.ErrorContext(ctx, "compute the numbers of a usage review", "usage_review_id", review.ID, "error", err)
		return false, s.endWaitingUsageReview(ctx, review.ID, gen.ReviewFailed, "The numbers could not be computed.")
	}
	if err := sqlcgen.New(s.pool).SetUsageReviewNumbers(ctx, sqlcgen.SetUsageReviewNumbersParams{ID: review.ID, Numbers: raw}); err != nil {
		return false, fmt.Errorf("store the numbers: %w", err)
	}
	if num(numbers.Totals.Runs) == 0 {
		return false, s.endWaitingUsageReview(ctx, review.ID, gen.ReviewDone, "")
	}
	return true, nil
}

// endWaitingUsageReview ends a review that has no live run.
func (s *Service) endWaitingUsageReview(ctx context.Context, id uuid.UUID, state gen.UsageReviewState, detail string) error {
	return s.Do(ctx, func(tx *Tx) error {
		review, err := tx.Queries().GetUsageReviewForUpdate(ctx, id)
		if err != nil {
			return fmt.Errorf("lock the usage review: %w", err)
		}
		if review.State != string(gen.ReviewWaiting) {
			return nil
		}
		return s.finishUsageReview(ctx, tx, id, state, "", detail)
	})
}

// finishUsageReview ends a review and its session. The caller holds the lock.
func (s *Service) finishUsageReview(ctx context.Context, tx *Tx, id uuid.UUID, state gen.UsageReviewState, comment, detail string) error {
	q := tx.Queries()
	p := sqlcgen.FinishUsageReviewParams{ID: id, State: string(state), FinishedAt: ptr(s.now())}
	if comment != "" {
		p.Comment = &comment
	}
	if detail != "" {
		p.FailureDetail = ptr(boundDetail(detail))
	}
	if err := q.FinishUsageReview(ctx, p); err != nil {
		return fmt.Errorf("finish the usage review: %w", err)
	}
	alive, err := q.GetAliveUsageReviewSession(ctx, sqlcgen.GetAliveUsageReviewSessionParams{UsageReviewID: &id, StepKey: usageReviewStepKey})
	switch {
	case db.IsNoRows(err):
	case err != nil:
		return fmt.Errorf("load session: %w", err)
	default:
		if err := q.EndSession(ctx, alive.ID); err != nil {
			return fmt.Errorf("end session: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindSession, ID: alive.ID})
	}
	PublishUsageReview(tx, id)
	tx.After(func(context.Context) { s.Wake() })
	return nil
}

// startUsageReview starts the run of the waiting review: it creates the session
// and the run, marks the review running and, after the commit, sends the start
// frame. The run gets no repository and no read token.
func (s *Service) startUsageReview(ctx context.Context, reviewID, runnerID uuid.UUID, choice startChoice) error {
	var start RunStart
	var runID uuid.UUID
	err := s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		if err := holdRunnerForRun(ctx, q, runnerID, s.now()); err != nil {
			return err
		}
		review, err := q.GetUsageReviewForUpdate(ctx, reviewID)
		if err != nil {
			return fmt.Errorf("lock the usage review: %w", err)
		}
		if review.State != string(gen.ReviewWaiting) || review.Numbers == nil {
			return errSkip
		}
		if err := holdCapacity(ctx, q, runnerID, choice); err != nil {
			return err
		}
		var numbers gen.UsageReviewNumbers
		if err := json.Unmarshal(review.Numbers, &numbers); err != nil {
			return fmt.Errorf("read the numbers: %w", err)
		}
		raw, err := EncodeUsageNumbers(numbers)
		if err != nil {
			return err
		}
		text, err := brief.BuildUsageReview(string(raw))
		if err != nil {
			return err
		}
		full, hash, err := withReleaseRules(text)
		if err != nil {
			return err
		}
		sessionID, err := s.usageReviewSession(ctx, tx, reviewID, runnerID, choice)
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
		if err := q.StartUsageReview(ctx, sqlcgen.StartUsageReviewParams{ID: reviewID, RunID: &runID}); err != nil {
			return fmt.Errorf("mark the usage review running: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID})
		PublishUsageReview(tx, reviewID)
		if s.observer != nil {
			wait, agentType := max(s.now().Sub(review.WaitingSince), 0), choice.agentType
			obs := s.observer
			tx.After(func(context.Context) { obs.RunStarted(agentType, wait) })
		}
		start = RunStart{
			RunID: runID, SessionID: sessionID, UsageReviewID: reviewID, StepKey: usageReviewStepKey,
			AgentType: choice.agentType, Model: choice.model, Thinking: choice.thinking, Account: choice.account, Login: choice.login, Brief: full,
			TimeoutSeconds: usageReviewTimeout, Cols: terminalCols, Rows: terminalRows,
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
		return s.usageReviewNotSent(ctx, runID, "No runner hub is connected.")
	}
	if err := s.hub.StartRun(ctx, runnerID, start); err != nil {
		return s.usageReviewNotSent(ctx, runID, err.Error())
	}
	return nil
}

// usageReviewSession returns the alive session of the review on the runner, or
// a new one.
func (s *Service) usageReviewSession(ctx context.Context, tx *Tx, reviewID, runnerID uuid.UUID, choice startChoice) (uuid.UUID, error) {
	q := tx.Queries()
	alive, err := q.GetAliveUsageReviewSession(ctx, sqlcgen.GetAliveUsageReviewSessionParams{UsageReviewID: &reviewID, StepKey: usageReviewStepKey})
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
	id, err := q.InsertUsageReviewSession(ctx, sqlcgen.InsertUsageReviewSessionParams{
		UsageReviewID: &reviewID, StepKey: usageReviewStepKey, StepName: usageReviewStepName, RunnerID: runnerID,
		Account: choice.account, Login: choice.login, AgentType: choice.agentType, Model: choice.model, Thinking: choice.thinking,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert session: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindSession, ID: id})
	return id, nil
}

// lockUsageReviewOfRun locks the review of a run. live tells whether the review
// still waits for this run.
func lockUsageReviewOfRun(ctx context.Context, q *sqlcgen.Queries, runID uuid.UUID) (review sqlcgen.UsageReview, live bool, err error) {
	id, err := q.GetUsageReviewOfRun(ctx, runID)
	if db.IsNoRows(err) {
		return review, false, nil
	}
	if err != nil {
		return review, false, fmt.Errorf("find the usage review of the run: %w", err)
	}
	review, err = q.GetUsageReviewForUpdate(ctx, id)
	if err != nil {
		return review, false, fmt.Errorf("lock the usage review: %w", err)
	}
	return review, review.State == string(gen.ReviewRunning) && review.RunID != nil && *review.RunID == runID, nil
}

// usageReviewNotSent undoes a run whose start frame could not be sent: the run
// is lost, the session ends and the review waits again without counting an
// attempt.
func (s *Service) usageReviewNotSent(ctx context.Context, runID uuid.UUID, detail string) error {
	s.logger.WarnContext(ctx, "start frame of a usage review not sent", "run_id", runID, "error", detail)
	return s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		if err := tx.endUnsentRun(ctx, runID, unsentDetail); err != nil {
			return err
		}
		review, live, err := lockUsageReviewOfRun(ctx, q, runID)
		if err != nil {
			return err
		}
		if err := q.EndSessionOfRunIfUnstarted(ctx, runID); err != nil {
			return fmt.Errorf("end session: %w", err)
		}
		if !live {
			return nil
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID})
		return s.requeueUsageReview(ctx, tx, review, unsentDetail, 1, review.Interruptions)
	})
}

// requeueUsageReview puts a review back to waiting. A run whose attempt is
// given back does not restart the wait, or a runner that refuses every start
// would keep the review open for ever. An interrupted run does restart it.
func (s *Service) requeueUsageReview(ctx context.Context, tx *Tx, review sqlcgen.UsageReview, detail string, refund, interruptions int32) error {
	since := s.now()
	if refund > 0 && interruptions <= review.Interruptions {
		since = review.WaitingSince
	}
	if err := tx.Queries().RequeueUsageReview(ctx, sqlcgen.RequeueUsageReviewParams{
		ID: review.ID, FailureDetail: ptr(boundDetail(detail)), Refund: refund, Interruptions: interruptions, WaitingSince: since,
	}); err != nil {
		return fmt.Errorf("requeue the usage review: %w", err)
	}
	PublishUsageReview(tx, review.ID)
	tx.After(func(context.Context) { s.Wake() })
	return nil
}

// usageReviewFinished handles the end of the run of a review. A failed run
// repeats once, an invalid result does not. A usage limit pauses the account
// and gives the attempt back. An interrupted run counts no attempt.
func (r *ReportsHandler) usageReviewFinished(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, fin RunFinished, forced *failure) error {
	s := r.s
	q := tx.Queries()
	review, live, err := lockUsageReviewOfRun(ctx, q, run.ID)
	if err != nil {
		return err
	}
	if live && fin.SignedOut {
		if err := r.signOut(ctx, tx, run); err != nil {
			return err
		}
	}
	tx.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	end := func(state string, outcome *string, f *failure) error {
		p := sqlcgen.EndRunParams{ID: run.ID, State: state, Outcome: outcome, ExitCode: toInt32(fin.ExitCode)}
		if f != nil {
			p.FailureDetail = &f.detail
			if state == "failed" {
				p.Failure = &f.kind
			}
		}
		return tx.endRun(ctx, p)
	}
	fail := func(detail string) error {
		return s.finishUsageReview(ctx, tx, review.ID, gen.ReviewFailed, "", detail)
	}
	if fin.Stopped {
		if err := end("stopped", nil, nil); err != nil || !live {
			return err
		}
		return fail("The run was stopped.")
	}
	if !live {
		return end("stopped", nil, &failure{kind: "runner_error", detail: "The review moved on while the run was alive."})
	}
	if forced == nil && interrupted(fin) {
		detail := interruptionDetail(fin)
		if err := end("lost", nil, &failure{detail: detail}); err != nil {
			return err
		}
		return s.interruptedUsageReview(ctx, tx, review, detail)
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
			return s.requeueUsageReview(ctx, tx, review, f.detail, 1, 0)
		}
		if f.kind != "invalid_result" && review.Attempts < maxFailures {
			return s.requeueUsageReview(ctx, tx, review, f.detail, 0, 0)
		}
		return fail(f.detail)
	}

	var numbers gen.UsageReviewNumbers
	if err := json.Unmarshal(review.Numbers, &numbers); err != nil {
		return fmt.Errorf("read the numbers: %w", err)
	}
	answer, perr := parseUsageReviewResult(*fin.Result, numbers)
	var invalid *errInvalidResult
	if errors.As(perr, &invalid) {
		if err := end("failed", nil, &failure{kind: "invalid_result", detail: invalid.detail}); err != nil {
			return err
		}
		return fail(invalid.detail)
	}
	if perr != nil {
		return perr
	}
	if err := end("succeeded", &answer.Outcome, nil); err != nil {
		return err
	}
	if answer.Outcome == outcomeBlocked {
		return fail("Blocked: " + answer.Comment)
	}
	for i, f := range answer.Findings {
		if err := q.InsertUsageReviewFinding(ctx, sqlcgen.InsertUsageReviewFindingParams{
			ReviewID: review.ID, Number: int32(i + 1), Refs: f.Refs, Title: f.Title, Cause: f.Cause, //nolint:gosec // At most 5.
			ProposalKind: string(f.Proposal.Kind), ProposalTitle: f.Proposal.Title, ProposalText: f.Proposal.Text,
		}); err != nil {
			return fmt.Errorf("store a finding: %w", err)
		}
	}
	if err := s.finishUsageReview(ctx, tx, review.ID, gen.ReviewDone, answer.Comment, ""); err != nil {
		return err
	}
	return tx.Notify(ctx, Notification{Kind: NotifyUsageReview, Audience: gen.AttentionAudiencePerson})
}

// loseUsageReviewRun ends the lost run of a review. A runner that stayed away
// fails the review. A run the runner does not list was interrupted, and a run
// that never started repeats like a failed run.
func (s *Service) loseUsageReviewRun(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, detail string, loss Loss) error {
	d := detail
	if err := tx.endRun(ctx, sqlcgen.EndRunParams{ID: run.ID, State: "lost", FailureDetail: &d}); err != nil {
		return err
	}
	tx.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	review, live, err := lockUsageReviewOfRun(ctx, tx.Queries(), run.ID)
	if err != nil || !live {
		return err
	}
	if loss == LossNotReported {
		return s.interruptedUsageReview(ctx, tx, review, detail)
	}
	if loss != LossRunnerAway && review.Attempts < maxFailures {
		return s.requeueUsageReview(ctx, tx, review, detail, 0, 0)
	}
	return s.finishUsageReview(ctx, tx, review.ID, gen.ReviewFailed, "", detail)
}

// interruptedUsageReview repeats the review of a run that ended with its runner.
// It counts no attempt, and the third in a row fails the review.
func (s *Service) interruptedUsageReview(ctx context.Context, tx *Tx, review sqlcgen.UsageReview, detail string) error {
	if n := review.Interruptions + 1; n >= maxInterruptions {
		return s.finishUsageReview(ctx, tx, review.ID, gen.ReviewFailed, "", interruptedTooOften(n, detail))
	}
	return s.requeueUsageReview(ctx, tx, review, detail, 1, review.Interruptions+1)
}

// refusedUsageReview puts the review of a run the runner refused back in the
// queue. The refusal is no failure: the attempt is given back.
func (s *Service) refusedUsageReview(ctx context.Context, tx *Tx, run sqlcgen.GetRunForUpdateRow, detail string) error {
	tx.Publish(events.Event{Kind: events.KindRun, ID: run.ID})
	review, live, err := lockUsageReviewOfRun(ctx, tx.Queries(), run.ID)
	if err != nil || !live {
		return err
	}
	return s.requeueUsageReview(ctx, tx, review, detail, 1, review.Interruptions)
}

// num is the value of an optional number of a row, 0 without one.
func num(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func ptr[T any](v T) *T { return &v }

// ReviewURL is the address of a usage review in the web app, empty when the
// server has no address of the web app. It has no language, like TaskURL.
func (s *Service) ReviewURL(id uuid.UUID) string {
	if s.appURL == "" {
		return ""
	}
	return s.appURL + "/usage/reviews/" + id.String()
}
