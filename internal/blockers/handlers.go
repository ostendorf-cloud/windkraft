// SPDX-License-Identifier: Elastic-2.0

// Package blockers lists what a person must change before runs can start: accounts without a
// billing or a budget, capacities without an account, and runners that are not ready, not connected or too old.
package blockers

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// Handlers implements the operation of the contract.
type Handlers struct {
	pool *pgxpool.Pool
}

// NewHandlers returns the handlers on a pool.
func NewHandlers(pool *pgxpool.Pool) *Handlers { return &Handlers{pool: pool} }

// The order of the kinds in the answer.
var kinds = []gen.RunBlockerKind{
	gen.RunBlockerKindBillingUnknown, gen.RunBlockerKindApiWithoutBudget, gen.RunBlockerKindCapacityWithoutAccount, gen.RunBlockerKindRunnerDisconnected, gen.RunBlockerKindRunnerNotReady, gen.RunBlockerKindRunnerOutdated,
}

// ListRunBlockers returns what blocks runs, by kind and then by name.
func (h *Handlers) ListRunBlockers(ctx context.Context, _ gen.ListRunBlockersRequestObject) (gen.ListRunBlockersResponseObject, error) {
	q := sqlcgen.New(h.pool)
	capacities, err := q.ListBlockerCapacities(ctx)
	if err != nil {
		return nil, fmt.Errorf("list capacities: %w", err)
	}
	out := []gen.RunBlocker{}
	used := map[string]bool{}
	listed := map[string]bool{}
	for _, c := range capacities {
		id, name := c.RunnerID, c.RunnerName
		if c.Account == nil {
			agentType := gen.AgentType(c.AgentType)
			out = append(out, gen.RunBlocker{Kind: gen.RunBlockerKindCapacityWithoutAccount, RunnerId: &id, RunnerName: &name, AgentType: &agentType})
		} else {
			used[*c.Account] = true
		}
		// The state of a runner is the same on each of its capacities.
		if listed[id.String()] {
			continue
		}
		listed[id.String()] = true
		switch {
		case c.OutdatedSince != nil:
			version := ""
			if c.Version != nil {
				version = *c.Version
			}
			out = append(out, gen.RunBlocker{Kind: gen.RunBlockerKindRunnerOutdated, RunnerId: &id, RunnerName: &name, Version: &version})
		case c.DisconnectedSince != nil:
			out = append(out, gen.RunBlocker{Kind: gen.RunBlockerKindRunnerDisconnected, RunnerId: &id, RunnerName: &name, Since: c.DisconnectedSince})
		case c.NotReadySince != nil && c.NotReadyCause != nil && c.NotReadyReason != nil:
			out = append(out, gen.RunBlocker{Kind: gen.RunBlockerKindRunnerNotReady, RunnerId: &id, RunnerName: &name, NotReady: &gen.RunnerNotReady{
				Cause: gen.RunnerNotReadyCause(*c.NotReadyCause), Reason: *c.NotReadyReason, Since: *c.NotReadySince,
			}})
		}
	}
	accounts, err := h.accounts(ctx, q, used)
	if err != nil {
		return nil, err
	}
	out = append(out, accounts...)
	// Stable: the capacities of one runner stay in the order of their agent type.
	slices.SortStableFunc(out, func(a, b gen.RunBlocker) int {
		return cmp.Or(
			cmp.Compare(slices.Index(kinds, a.Kind), slices.Index(kinds, b.Kind)),
			cmp.Compare(name(a), name(b)),
		)
	})
	return gen.ListRunBlockers200JSONResponse{Items: out}, nil
}

func name(b gen.RunBlocker) string {
	if b.Account != nil {
		return *b.Account
	}
	return *b.RunnerName
}

// accounts returns the entries of the used accounts. engine.Eligible decides, as it does for the
// scheduler, so the list and the scheduler cannot disagree.
func (h *Handlers) accounts(ctx context.Context, q *sqlcgen.Queries, used map[string]bool) ([]gen.RunBlocker, error) {
	rows, err := q.ListProviderAccounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list provider accounts: %w", err)
	}
	budgets, err := usagestore.New(h.pool).Budgets(ctx, time.Now())
	if err != nil {
		return nil, fmt.Errorf("read budgets: %w", err)
	}
	hasBudget := map[string]bool{}
	for _, b := range budgets {
		hasBudget[b.Account] = b.MonthlyMicros != nil || b.DailyMicros != nil
	}
	var out []gen.RunBlocker
	for _, r := range rows {
		if !used[r.Name] {
			continue
		}
		reason := engine.Eligible(engine.Candidate{
			Account:   &engine.AccountInfo{Name: r.Name, Family: r.Family, Billing: r.Billing},
			HasBudget: hasBudget[r.Name], ProjectPrivate: true,
		})
		// The other reasons, such as a limit pause, are not for this list.
		if reason == engine.ReasonBillingUnknown {
			out = append(out, gen.RunBlocker{Kind: gen.RunBlockerKindBillingUnknown, Account: &r.Name})
		}
		if reason == engine.ReasonAPIWithoutBudget {
			out = append(out, gen.RunBlocker{Kind: gen.RunBlockerKindApiWithoutBudget, Account: &r.Name})
		}
	}
	return out, nil
}
