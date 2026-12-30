// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// freeSlotsRepeat is how long free slots do not wake the orchestrator again:
// each such turn costs a run of a model.
const freeSlotsRepeat = 30 * time.Minute

// wakeFreeSlots wakes an orchestrator that starts tasks of others by itself,
// while a slot is free and a task in the backlog could use one. It runs after
// every run of the tick is placed, so a slot that is still free means that
// nothing is ready.
func (t *tick) wakeFreeSlots(ctx context.Context, _ *sqlcgen.Queries) error {
	if !t.anyFree() {
		return nil
	}
	return t.s.Do(ctx, func(tx *Tx) error {
		standing, err := tx.standing(ctx)
		if err != nil || !standing.On || standing.NotReacting != nil || !standing.Alone[gen.KeyStartOthers] {
			return err
		}
		woken, err := tx.q.FreeSlotsWoken(ctx, t.now.Add(-freeSlotsRepeat))
		if err != nil {
			return fmt.Errorf("look for the last wake for free slots: %w", err)
		}
		if woken {
			return nil
		}
		fits, err := t.backlogFits(ctx, tx.q, standing.Alone[gen.KeyTasks])
		if err != nil || !fits {
			return err
		}
		detail := "1 runner slot is free and no task is ready."
		if n := t.freeSlots(); n != 1 {
			detail = fmt.Sprintf("%d runner slots are free and no task is ready.", n)
		}
		return tx.WakeOrchestrator(ctx, WakeEvent{Kind: WakeFreeSlots, Detail: detail})
	})
}

// backlogFits reports whether a task of the backlog that the orchestrator may
// start could run now: on a runner that its project allows and that serves its
// repository, with an account of any provider. Tasks that fit nowhere do not
// hide the ones behind them.
func (t *tick) backlogFits(ctx context.Context, q *sqlcgen.Queries, own bool) (bool, error) {
	cursor := sqlcgen.ListStartableBacklogParams{
		Own: own, Others: true, AfterPlace: -2, AfterCreated: time.Time{}, AfterID: uuid.Nil, PageSize: batch,
	}
	refs, _ := t.refsOfChoices(nil)
	checked := map[uuid.UUID]bool{}
	for {
		rows, err := q.ListStartableBacklog(ctx, cursor)
		if err != nil {
			return false, fmt.Errorf("list the backlog: %w", err)
		}
		for _, w := range rows {
			if checked[w.ProjectID] {
				continue
			}
			checked[w.ProjectID] = true
			private, ok := t.private[w.ProjectID]
			if !ok {
				if private, err = q.GetProjectPrivate(ctx, w.ProjectID); err != nil {
					return false, fmt.Errorf("read the project: %w", err)
				}
				t.private[w.ProjectID] = private
			}
			runners, err := t.candidates(ctx, q, w.ProjectID, nil)
			if err != nil {
				return false, err
			}
			p := &placement{project: w.ProjectID, refs: refs, private: private}
			if len(t.optionsOn(p, servingRepository(runners, w.RepositoryUrl))) > 0 {
				return true, nil
			}
		}
		if len(rows) < batch {
			return false, nil
		}
		last := rows[len(rows)-1]
		cursor.AfterPlace, cursor.AfterNotRan, cursor.AfterCreated, cursor.AfterID = last.Place, last.NotRan, last.CreatedAt, last.ID
	}
}

// freeSlots counts the free slots of the accounts that may take a run now.
func (t *tick) freeSlots() int {
	// A private project is the most lenient: every account may work for it.
	p := &placement{private: true}
	n := 0
	for _, r := range t.runners {
		for _, c := range r.capacities {
			if c.account != "" && t.free(r, c) && slices.Contains(anyProvider, c.agentType) && t.reasonFor(p, c, "") == "" {
				n += c.slots - c.busy
			}
		}
	}
	return n
}
