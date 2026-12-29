// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

func anyLimit(l usagestore.Limits) bool {
	return l.Tokens != nil && *l.Tokens > 0 || l.CostMicros != nil || l.Runs != nil || l.RunSeconds != nil
}

// EffectiveLimits returns the limits that apply to a task now and what it
// used, read in the transaction of tx.
func (t *Tx) EffectiveLimits(ctx context.Context, row sqlcgen.Task) (usagestore.Limits, usagestore.Used, error) {
	return usagestore.EffectiveLimits(ctx, t.q, row)
}

// CheckRetryLimit refuses a retry of a task that stopped at a limit while it is
// still over one. The decision is pure and cannot read the usage, so the
// service checks it before.
func (t *Tx) CheckRetryLimit(ctx context.Context, row sqlcgen.Task) error {
	if row.State != StateNeedsAttention || row.AttentionReason == nil || *row.AttentionReason != ReasonLimitReached {
		return nil
	}
	limits, used, err := t.EffectiveLimits(ctx, row)
	if err != nil {
		return err
	}
	if st := usagestore.CheckLimits(used, limits); st.Reached {
		return problem.InvalidState("The task is still over its limit: raise the limit of the task first. " + st.Detail)
	}
	return nil
}

// limitReached moves a waiting task that used a limit to needs attention and
// reports whether it did.
func (t *tick) limitReached(ctx context.Context, w sqlcgen.ListWaitingTasksRow, step gen.Step) (bool, error) {
	limits := usagestore.Effective(usagestore.Limits{CostMicros: w.LimitCostMicros, Runs: w.LimitRuns, RunSeconds: w.LimitRunSeconds}, t.limits)
	resolved := workflow.ResolveTokens(step.Key, step.Agent, t.settings, w.LimitTokens)
	limits.Tokens = &resolved.TaskLimitTokens
	if !anyLimit(limits) {
		return false, nil
	}
	st, err := usagestore.New(t.s.pool).TaskLimitState(ctx, w.ID, limits)
	if err != nil {
		return false, err
	}
	if !st.Reached {
		return false, nil
	}
	if _, err := t.s.Apply(ctx, w.ID, Command{Kind: CmdAttention, Reason: ReasonLimitReached, Detail: st.Detail}); err != nil && !isInvalidState(err) {
		return false, fmt.Errorf("stop task %d at its limit: %w", w.Number, err)
	}
	return true, nil
}
