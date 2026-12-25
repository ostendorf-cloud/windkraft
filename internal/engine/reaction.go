// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// An item of the orchestrator that gets no reaction goes to a person
// (decisions/0009, point 9).
const (
	// failedTurnsLimit is how many failed turns in a row say that the built-in
	// orchestrator does not react.
	failedTurnsLimit = 3
	// noCallAfter is how long an item waits without a call of the external
	// session before that says the same.
	noCallAfter = 30 * time.Minute
	// maxHeldNamed is how many held items the notification names.
	maxHeldNamed = 10
)

// NotReacting is what the one notification about an orchestrator that does not
// react says.
type NotReacting struct {
	Cause gen.OrchestratorNotReactingCause `json:"cause"`
	Since time.Time                        `json:"since"`
	// Moved is how many waiting items went to a person.
	Moved int `json:"moved"`
	// HeldTotal counts the held items that stay, Held names the first of them.
	HeldTotal int        `json:"held_total"`
	Held      []HeldItem `json:"held"`
}

// HeldItem names a held item.
type HeldItem struct {
	Number int64  `json:"number"`
	Title  string `json:"title"`
}

// clockStart is when the clock of an item with the orchestrator started: the
// later of the time it began to wait there and the end of its last hold.
func clockStart(waitingSince, holdEndedAt time.Time) time.Time {
	if holdEndedAt.After(waitingSince) {
		return holdEndedAt
	}
	return waitingSince
}

// overdue reports whether one item goes to a person for a missing reaction.
func overdue(now, start time.Time, after time.Duration, held, reacted bool) bool {
	return !held && !reacted && now.Sub(start) >= after
}

// noCall reports whether an item that is not held shows that the external
// session is gone. It counts from the latest of the start of the clock of the
// item, the last call, the creation of the token and the start of this process.
func noCall(now, start, serverStart time.Time, lastCall, tokenCreated *time.Time) bool {
	latest := clockStart(start, serverStart)
	for _, t := range []*time.Time{lastCall, tokenCreated} {
		if t != nil {
			latest = clockStart(latest, *t)
		}
	}
	return now.Sub(latest) >= noCallAfter
}

// reasonNotReacting is why an item needs a person while the orchestrator does
// not react.
func reasonNotReacting(cause gen.OrchestratorNotReactingCause) gen.PersonReason {
	if cause == gen.CauseDailyLimit {
		return gen.PersonReasonOrchestratorLimit
	}
	return gen.PersonReasonNoReaction
}

// CheckReaction hands items to a person that the orchestrator does not react
// to: first all of them when it does not react at all, then single ones and
// the runners that are not ready or not connected. Every tick calls it.
func (s *Service) CheckReaction(ctx context.Context) error {
	o, err := sqlcgen.New(s.pool).GetOrchestrator(ctx)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the orchestrator: %w", err)
	}
	if o.Mode == string(gen.ModeOff) {
		return nil
	}
	var errs []error
	if o.Mode == string(gen.ModeExternal) && o.NotReactingCause == nil {
		if err := s.Do(ctx, func(tx *Tx) error { return tx.checkNoCall(ctx) }); err != nil {
			errs = append(errs, err)
		}
	}
	after := time.Duration(o.NoReactionMinutes) * time.Minute
	q := sqlcgen.New(s.pool)
	items, err := q.ListOrchestratorClocks(ctx, nil)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("list the items of the orchestrator: %w", err))...)
	}
	for _, i := range items {
		// Without a lock first: an item that is not due costs no write.
		if !overdue(s.now(), clockStart(i.WaitingSince, i.HoldEndedAt), after, i.Held, false) {
			continue
		}
		if err := s.Do(ctx, func(tx *Tx) error { return tx.handOver(ctx, i.ID) }); err != nil {
			s.logger.ErrorContext(ctx, "hand an item to a person", slog.String("task_id", i.ID.String()), slog.Any("error", err))
			errs = append(errs, err)
		}
	}
	runners, err := q.ListOrchestratorRunners(ctx)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("list the runners of the orchestrator: %w", err))...)
	}
	for _, r := range runners {
		if s.now().Sub(r.Since) < after {
			continue
		}
		if err := s.Do(ctx, func(tx *Tx) error { return tx.handOverRunner(ctx, r) }); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// handOver moves one item to a person, after it checked everything again under
// the lock of the task. An action of the gate that was faster wins: it holds
// the same lock until its entry of the log is stored.
func (t *Tx) handOver(ctx context.Context, taskID uuid.UUID) error {
	o, err := t.q.GetOrchestratorForShare(ctx)
	if err != nil {
		return fmt.Errorf("read the orchestrator: %w", err)
	}
	if o.Mode == string(gen.ModeOff) {
		return nil
	}
	row, snap, steps, err := t.Snapshot(ctx, taskID, true)
	if err != nil {
		return err
	}
	items, err := t.q.ListOrchestratorClocks(ctx, &taskID)
	if err != nil || len(items) == 0 {
		return err
	}
	start := clockStart(items[0].WaitingSince, items[0].HoldEndedAt)
	reacted, err := t.q.HasReaction(ctx, sqlcgen.HasReactionParams{TaskID: taskID, Since: start})
	if err != nil {
		return fmt.Errorf("look for a reaction: %w", err)
	}
	if !overdue(t.s.now(), start, time.Duration(o.NoReactionMinutes)*time.Minute, items[0].Held, reacted) {
		return nil
	}
	cause := gen.CauseNoCall
	if o.NotReactingCause != nil {
		cause = gen.OrchestratorNotReactingCause(*o.NotReactingCause)
	}
	_, err = t.TransitionFrom(ctx, row, snap, steps, Command{
		Kind: CmdNoReaction, PersonReason: reasonNotReacting(cause), Since: start,
	})
	return err
}

// handOverRunner tells a person about a runner that is not ready or not
// connected and got no reaction. It is handed over once: a runner that is ready
// or back forgets it.
func (t *Tx) handOverRunner(ctx context.Context, r sqlcgen.ListOrchestratorRunnersRow) error {
	n := Notification{Kind: NotificationKind(r.Kind), Reason: r.Cause, Audience: gen.AttentionAudiencePerson, RunnerID: r.ID}
	var err error
	if n.Kind == NotifyRunnerDisconnected {
		var row sqlcgen.HandOverDisconnectedRunnerRow
		row, err = t.q.HandOverDisconnectedRunner(ctx, r.ID)
		n.Title, n.Since = row.Name, row.DisconnectedSince
	} else {
		n.Title, err = t.q.HandOverRunner(ctx, r.ID)
	}
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("hand over a runner: %w", err)
	}
	return t.Notify(ctx, n)
}

// lockOrchestrator locks the row of the orchestrator. Without one the mode is
// off.
func (t *Tx) lockOrchestrator(ctx context.Context) (sqlcgen.GetOrchestratorForUpdateRow, bool, error) {
	o, err := t.q.GetOrchestratorForUpdate(ctx)
	if db.IsNoRows(err) {
		return o, false, nil
	}
	if err != nil {
		return o, false, fmt.Errorf("lock the orchestrator: %w", err)
	}
	return o, true, nil
}

func (t *Tx) checkNoCall(ctx context.Context) error {
	o, ok, err := t.lockOrchestrator(ctx)
	if err != nil || !ok || o.Mode != string(gen.ModeExternal) || o.NotReactingCause != nil {
		return err
	}
	gone := func(start time.Time) bool {
		return noCall(t.s.now(), start, t.s.startedAt, o.TokenLastUsedAt, o.TokenCreatedAt)
	}
	items, err := t.q.ListOrchestratorClocks(ctx, nil)
	if err != nil {
		return fmt.Errorf("list the items of the orchestrator: %w", err)
	}
	found := false
	for _, i := range items {
		found = found || (!i.Held && gone(clockStart(i.WaitingSince, i.HoldEndedAt)))
	}
	runners, err := t.q.ListOrchestratorRunners(ctx)
	if err != nil {
		return fmt.Errorf("list the runners of the orchestrator: %w", err)
	}
	for _, r := range runners {
		found = found || gone(r.Since)
	}
	if !found {
		return nil
	}
	return t.stopReacting(ctx, gen.CauseNoCall)
}

// stopReacting stores that the orchestrator does not react, with the one
// notification about it. The items move after the commit, each in its own
// transaction, and every tick moves what is left. The row of the orchestrator
// must be locked. It locks no task, because the gate locks the orchestrator
// before the task.
func (t *Tx) stopReacting(ctx context.Context, cause gen.OrchestratorNotReactingCause) error {
	now := t.s.now()
	if err := t.setNotReacting(ctx, &cause, &now); err != nil {
		return err
	}
	items, err := t.q.ListOrchestratorClocks(ctx, nil)
	if err != nil {
		return fmt.Errorf("list the items of the orchestrator: %w", err)
	}
	n := NotReacting{Cause: cause, Since: now, Held: []HeldItem{}}
	for _, i := range items {
		if !i.Held {
			n.Moved++
			continue
		}
		n.HeldTotal++
		if len(n.Held) < maxHeldNamed {
			n.Held = append(n.Held, HeldItem{Number: i.Number, Title: cutTitle(i.Title)})
		}
	}
	runners, err := t.q.ListOrchestratorRunners(ctx)
	if err != nil {
		return fmt.Errorf("list the runners of the orchestrator: %w", err)
	}
	n.Moved += len(runners)
	if err := t.q.HandOverRunners(ctx); err != nil {
		return fmt.Errorf("hand over the runners: %w", err)
	}
	t.After(func(ctx context.Context) {
		if err := t.s.Reassign(ctx); err != nil {
			t.s.logger.ErrorContext(ctx, "move the items of the orchestrator", slog.Any("error", err))
		}
	})
	return t.Notify(ctx, Notification{
		Kind: NotifyNeedsPerson, Reason: ReasonOrchestratorNotReacting, Audience: gen.AttentionAudiencePerson,
		Level: LevelImportant, Orchestrator: &n,
	})
}

func (t *Tx) setNotReacting(ctx context.Context, cause *gen.OrchestratorNotReactingCause, since *time.Time) error {
	if err := t.q.SetNotReacting(ctx, sqlcgen.SetNotReactingParams{Cause: (*string)(cause), Since: since}); err != nil {
		return fmt.Errorf("store whether the orchestrator reacts: %w", err)
	}
	t.Publish(events.Event{Kind: events.KindOrchestrator, ID: uuid.Nil})
	t.Publish(events.Event{Kind: events.KindInbox})
	return nil
}

// TurnEnded counts the turns of the built-in orchestrator that failed in a
// row. It can be called more than once with the same value, except that every
// failed turn counts.
func (t *Tx) TurnEnded(ctx context.Context, ok bool) error {
	o, found, err := t.lockOrchestrator(ctx)
	if err != nil || !found || o.Mode != string(gen.ModeBuiltIn) {
		return err
	}
	failed := int32(0)
	if !ok {
		failed = min(o.FailedTurns+1, failedTurnsLimit)
	}
	if err := t.q.SetFailedTurns(ctx, failed); err != nil {
		return fmt.Errorf("count the failed turns: %w", err)
	}
	switch {
	case ok && o.NotReactingCause != nil && *o.NotReactingCause == string(gen.CauseFailedTurns):
		return t.setNotReacting(ctx, nil, nil)
	case failed >= failedTurnsLimit && o.NotReactingCause == nil:
		return t.stopReacting(ctx, gen.CauseFailedTurns)
	}
	return nil
}

// DailyLimit says whether the daily cost limit of the built-in orchestrator is
// reached. It can be called repeatedly with the same value.
func (t *Tx) DailyLimit(ctx context.Context, reached bool) error {
	o, found, err := t.lockOrchestrator(ctx)
	if err != nil || !found || o.Mode != string(gen.ModeBuiltIn) {
		return err
	}
	switch {
	case reached && o.NotReactingCause == nil:
		return t.stopReacting(ctx, gen.CauseDailyLimit)
	case !reached && o.NotReactingCause != nil && *o.NotReactingCause == string(gen.CauseDailyLimit):
		if o.FailedTurns < failedTurnsLimit {
			return t.setNotReacting(ctx, nil, nil)
		}
		// The turns failed as well: it still does not react.
		cause := gen.CauseFailedTurns
		return t.setNotReacting(ctx, &cause, o.NotReactingSince)
	}
	return nil
}

// OrchestratorCalled ends the state "no call": the external session is back.
// What went to a person stays there.
func (s *Service) OrchestratorCalled(ctx context.Context) error {
	return s.Do(ctx, func(tx *Tx) error {
		o, found, err := tx.lockOrchestrator(ctx)
		if err != nil || !found || o.NotReactingCause == nil || *o.NotReactingCause != string(gen.CauseNoCall) {
			return err
		}
		return tx.setNotReacting(ctx, nil, nil)
	})
}
