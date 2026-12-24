// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/task"
)

var errStale = problem.Conflict("A value changed since the proposal, so it was not performed")

// unchanged refuses a proposal that would overwrite a value someone changed
// since: it locks what the action writes over and compares it with the values
// the proposal holds. A workflow needs no comparison, because the request names
// the version it replaces. The other actions write over nothing.
func unchanged(ctx context.Context, q *sqlcgen.Queries, a Action, before []byte) error {
	var now any
	switch a.Operation {
	case opUpdateTask:
		body, err := bodyOf[gen.TaskUpdate](a)
		if err != nil {
			return err
		}
		row, err := lockTask(ctx, q, a.TaskID)
		if err != nil {
			return err
		}
		if now, err = valuesOf(ctx, q, row, body); err != nil {
			return err
		}
	case opSetTargetRelease:
		body, err := bodyOf[gen.SetTargetRelease](a)
		if err != nil {
			return err
		}
		ids := task.SortedIDs(body.TaskIds)
		if _, err := q.LockTasksForRelease(ctx, ids); err != nil {
			return fmt.Errorf("lock tasks: %w", err)
		}
		if now, err = releasesOf(ctx, q, ids); err != nil {
			return err
		}
	case opEndTaskHold:
		// The proposal ends the hold a person saw, not one set since.
		row, err := lockTask(ctx, q, a.TaskID)
		if err != nil {
			return err
		}
		id, err := q.GetOpenHoldID(ctx, row.ID)
		if db.IsNoRows(err) {
			return errStale
		}
		if err != nil {
			return fmt.Errorf("read the hold: %w", err)
		}
		was, err := decode[holdValue](before)
		if err != nil {
			return err
		}
		if was.HoldID == nil || *was.HoldID != id {
			return errStale
		}
		return nil
	case opUpdateRule:
		if a.RuleID == nil {
			return errStale
		}
		rule, err := q.GetOrchestratorRule(ctx, *a.RuleID)
		if db.IsNoRows(err) {
			return errStale
		}
		if err != nil {
			return fmt.Errorf("read the rule: %w", err)
		}
		now = ruleValuesOf(rule)
	case opReplaceBudgets:
		var err error
		if now, err = lockBudgets(ctx, q); err != nil {
			return err
		}
	default:
		return nil
	}
	raw, err := jsonOf(now)
	if err != nil {
		return err
	}
	same, err := sameJSON(raw, before)
	if err != nil {
		return err
	}
	if !same {
		return errStale
	}
	return nil
}

// sameJSON compares two documents by value: the database orders keys its own
// way.
func sameJSON(a, b []byte) (bool, error) {
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		return false, fmt.Errorf("read the current values: %w", err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		return false, fmt.Errorf("read the log entry: %w", err)
	}
	return reflect.DeepEqual(x, y), nil
}
