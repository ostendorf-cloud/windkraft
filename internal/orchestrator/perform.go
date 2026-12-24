// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// What the checks of Watch wait for.
const (
	slowAfter      = 15 * time.Minute
	slowSample     = 10
	releaseHeld    = 24 * time.Hour
	fallbackWait   = 30 * time.Minute
	fallbackRepeat = 2 * time.Hour
	// maxTries is how often the server tries an action that it fails at.
	maxTries = 20
)

// storedAction is one action of a result, as it waits to be performed.
type storedAction struct {
	id     uuid.UUID
	state  gen.OrchestratorActionState
	taskID *uuid.UUID
	action gen.OrchestratorTurnAction
}

// PerformTurn implements engine.Turns. It performs the pending actions one by one,
// each in its own transaction, so a restart continues where it stopped.
func (g *Gate) PerformTurn(ctx context.Context, turnID uuid.UUID) error {
	rows, err := sqlcgen.New(g.svc.Pool()).ListActionsOfTurn(ctx, turnID)
	if err != nil {
		return fmt.Errorf("list the actions: %w", err)
	}
	done := make([]storedAction, len(rows))
	for i, r := range rows {
		s := storedAction{id: r.ID, state: gen.OrchestratorActionState(r.State), taskID: r.TaskID}
		if err := json.Unmarshal(r.Action, &s.action); err != nil {
			return fmt.Errorf("read a stored action: %w", err)
		}
		if s.state == gen.ActionPending {
			if s.state, s.taskID, err = g.performStored(ctx, s, done[:i]); err != nil {
				if err := g.giveUp(ctx, s.id, err); err != nil {
					return err
				}
				s.state = gen.ActionFailed
			}
			if err := g.svc.Do(ctx, func(tx *engine.Tx) error {
				tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: turnID})
				return nil
			}); err != nil {
				return err
			}
		}
		done[i] = s
	}
	return g.svc.Do(ctx, func(tx *engine.Tx) error { return tx.FinishTurnActions(ctx, turnID) })
}

// giveUp counts a try the server failed at and returns the error, so the action
// is tried again. After maxTries it is stored as failed, so that one action
// does not hold every later turn.
func (g *Gate) giveUp(ctx context.Context, id uuid.UUID, cause error) error {
	// A shutdown is no failure of the action.
	if ctx.Err() != nil {
		return cause
	}
	n, err := sqlcgen.New(g.svc.Pool()).CountActionFailure(ctx, id)
	if db.IsNoRows(err) {
		return cause
	}
	if err != nil {
		return errors.Join(cause, fmt.Errorf("count the failure: %w", err))
	}
	if n < maxTries {
		return cause
	}
	return g.settle(ctx, id, gen.ActionFailed, "The server could not perform the action.")
}

// performStored performs one stored action and returns what came of it. An
// error says that it stays pending.
func (g *Gate) performStored(ctx context.Context, s storedAction, earlier []storedAction) (gen.OrchestratorActionState, *uuid.UUID, error) {
	var raw []byte
	if s.action.Body != nil {
		b, err := json.Marshal(s.action.Body)
		if err != nil {
			return s.state, nil, fmt.Errorf("read the body: %w", err)
		}
		raw = b
	}
	a, err := action(s.action, raw)
	if err != nil {
		return gen.ActionFailed, nil, g.settle(ctx, s.id, gen.ActionFailed, "The body does not fit the operation.")
	}
	a.StoredID = &s.id
	if s.action.After != nil {
		task, why := afterTask(s.action, earlier)
		if why != "" {
			return gen.ActionFailed, nil, g.settle(ctx, s.id, gen.ActionFailed, why)
		}
		a.TaskID = task
	}
	if waits := list(s.action.BlockedByNew); len(waits) > 0 {
		body, ok := a.Body.(gen.TaskCreate)
		if !ok {
			return gen.ActionFailed, nil, g.settle(ctx, s.id, gen.ActionFailed, "The body does not fit the operation.")
		}
		blocked := slices.Clone(list(body.BlockedBy))
		for _, at := range waits {
			if at >= len(earlier) || earlier[at].state != gen.ActionDone || earlier[at].taskID == nil {
				return gen.ActionFailed, nil, g.settle(ctx, s.id, gen.ActionFailed,
					fmt.Sprintf("Not performed: the task it is blocked by, action %d, was not created.", at+1))
			}
			blocked = append(blocked, *earlier[at].taskID)
		}
		body.BlockedBy = &blocked
		a.Body = body
	}
	res, err := g.Perform(ctx, a)
	var refusal *problem.Error
	switch {
	case err == nil:
	case errors.Is(err, errSettled):
	case errors.Is(err, errNever):
		return gen.ActionRefused, nil, nil
	case errors.As(err, &refusal):
		state := gen.ActionFailed
		status := refusal.Status
		if status == http.StatusForbidden || refusal.Code == gen.Forbidden || refusal.Code == gen.SessionRequired {
			state = gen.ActionRefused
		}
		return state, nil, g.settle(ctx, s.id, state, refusalText(refusal))
	default:
		// What the server could not do stays pending and is tried again.
		return s.state, nil, fmt.Errorf("perform %s: %w", a.Operation, err)
	}
	row, err := sqlcgen.New(g.svc.Pool()).GetTurnAction(ctx, s.id)
	if err != nil {
		return s.state, nil, fmt.Errorf("read the action after %d: %w", res.Status, err)
	}
	return gen.OrchestratorActionState(row.State), row.TaskID, nil
}

// afterTask returns the task of the earlier action that a round names with
// after, or why the round cannot start. A turn does not know the ID of a task it
// creates in the same result, and a question that did not reach its task must
// not be asked.
func afterTask(a gen.OrchestratorTurnAction, earlier []storedAction) (*uuid.UUID, string) {
	at := *a.After
	switch {
	case a.Operation != opRequestOpinions:
		return nil, "Not performed: only a round of opinions takes after."
	case a.TaskId != nil:
		return nil, "Not performed: a round takes either task_id or after."
	case at < 0 || at >= len(earlier):
		return nil, "Not performed: after names no earlier action."
	}
	first := earlier[at]
	switch {
	case first.action.Operation != opCreateTask && first.action.Operation != opCreateComment:
		return nil, "Not performed: after names an action that creates no task and no comment."
	case first.state == gen.ActionProposed:
		return nil, fmt.Sprintf("Not performed: action %d waits for a person, so the question is not on the task yet.", at+1)
	case first.state != gen.ActionDone || first.taskID == nil:
		return nil, fmt.Sprintf("Not performed: action %d was not performed, so the question is not on the task.", at+1)
	}
	return first.taskID, ""
}

func refusalText(e *problem.Error) string {
	parts := []string{e.Title}
	if e.Detail != "" {
		parts = append(parts, e.Detail)
	}
	for _, f := range e.Fields {
		parts = append(parts, f.Field+" ("+string(f.Code)+")")
	}
	text := []rune(strings.Join(parts, ": "))
	if len(text) == 0 {
		return string(e.Code)
	}
	return string(text[:min(len(text), 1000)])
}

// settle stores what came of an action that the gate did not store itself.
func (g *Gate) settle(ctx context.Context, id uuid.UUID, state gen.OrchestratorActionState, detail string) error {
	return g.svc.Do(ctx, func(tx *engine.Tx) error {
		a := Action{StoredID: &id}
		if err := lockStored(ctx, tx.Queries(), a); errors.Is(err, errSettled) {
			return nil
		} else if err != nil {
			return err
		}
		return settleStored(ctx, tx, a, state, detail, nil, nil)
	})
}

// Watch implements engine.Turns: it writes the events that no change reports.
func (g *Gate) Watch(ctx context.Context, slow bool) error {
	now := g.svc.Now()
	err := g.svc.Do(ctx, func(tx *engine.Tx) error {
		fired, err := tx.Queries().FireDueTimes(ctx, now)
		if err != nil {
			return fmt.Errorf("fire the times: %w", err)
		}
		for _, t := range fired {
			if err := tx.WakeOrchestrator(ctx, engine.WakeEvent{Kind: engine.WakeTime, Object: t.ID.String(), Detail: t.Note}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || !slow {
		return err
	}
	return errors.Join(g.watchRuns(ctx, now), g.watchReleases(ctx, now), g.watchFallback(ctx, now))
}

func (g *Gate) watchRuns(ctx context.Context, now time.Time) error {
	return g.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		runs, err := q.ListRunningTaskRuns(ctx, now.Add(-slowAfter))
		if err != nil {
			return fmt.Errorf("list the long runs: %w", err)
		}
		for _, r := range runs {
			took, err := q.ListStepDurations(ctx, sqlcgen.ListStepDurationsParams{WorkflowID: r.WorkflowID, StepKey: r.StepKey})
			if err != nil {
				return fmt.Errorf("list the durations: %w", err)
			}
			if len(took) < slowSample {
				continue
			}
			slices.Sort(took)
			// 9 of 10 ended sooner.
			limit := time.Duration(took[int(math.Ceil(float64(len(took))*0.9))-1] * float64(time.Second))
			running := now.Sub(r.StartedAt)
			if running <= limit {
				continue
			}
			if err := tx.WakeOrchestrator(ctx, engine.WakeEvent{
				Kind: engine.WakeRunSlow, RunID: &r.RunID, TaskID: &r.TaskID, Delay: engine.WakeWindow,
				Detail: fmt.Sprintf("%s runs for %d minutes, 9 of 10 runs took at most %d",
					r.StepName, int(running.Minutes()), int(limit.Minutes())),
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (g *Gate) watchReleases(ctx context.Context, now time.Time) error {
	return g.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		releases, err := q.ListPlannedReleases(ctx)
		if err != nil {
			return fmt.Errorf("list the releases: %w", err)
		}
		for _, r := range releases {
			mark, err := q.GetReleaseMark(ctx, sqlcgen.GetReleaseMarkParams{ProjectID: r.ProjectID, Release: r.Release})
			known := err == nil
			if err != nil && !db.IsNoRows(err) {
				return fmt.Errorf("read the mark of a release: %w", err)
			}
			kind := ""
			switch {
			case r.Open == 0 && r.Done > 0:
				kind = engine.WakeReleaseDone
			case r.Open == 1 && r.Done > 0 && now.Sub(r.LastDoneAt) > releaseHeld:
				kind = engine.WakeReleaseHeld
			}
			same := known && mark.OpenTasks == r.OpenTasks
			noted := same && mark.Noted
			if kind != "" && !noted {
				text := "Every task planned for release " + r.Release + " of " + r.ProjectName + " is done."
				if kind == engine.WakeReleaseHeld {
					text = "One task holds release " + r.Release + " of " + r.ProjectName + " back, the others are done for over a day."
				}
				if err := tx.WakeOrchestrator(ctx, engine.WakeEvent{
					Kind: kind, ProjectID: &r.ProjectID, Release: r.Release, Detail: text, Delay: engine.WakeWindow,
				}); err != nil {
					return err
				}
				noted = true
			}
			if !same || noted != mark.Noted {
				if err := q.SetReleaseMark(ctx, sqlcgen.SetReleaseMarkParams{
					ProjectID: r.ProjectID, Release: r.Release, OpenTasks: r.OpenTasks, Noted: noted,
				}); err != nil {
					return fmt.Errorf("mark a release: %w", err)
				}
			}
		}
		return nil
	})
}

func (g *Gate) watchFallback(ctx context.Context, now time.Time) error {
	return g.svc.Do(ctx, func(tx *engine.Tx) error {
		due, err := tx.Queries().NeedsFallback(ctx, sqlcgen.NeedsFallbackParams{
			WaitingBefore: now.Add(-fallbackWait), CheckedAfter: now.Add(-fallbackRepeat),
		})
		if err != nil {
			return fmt.Errorf("check the waiting items: %w", err)
		}
		if due == nil || !*due {
			return nil
		}
		return tx.WakeOrchestrator(ctx, engine.WakeEvent{Kind: engine.WakeFallback})
	})
}
