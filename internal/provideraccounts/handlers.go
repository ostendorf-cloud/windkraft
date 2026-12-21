// SPDX-License-Identifier: Elastic-2.0

// Package provideraccounts serves the provider accounts: the logins of the
// agent programs, with their model family, billing and reserve.
package provideraccounts

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// Handlers implements the provider account operations of the contract.
type Handlers struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// NewHandlers returns the handlers on a pool. A nil clock is the system clock.
func NewHandlers(pool *pgxpool.Pool, now func() time.Time) *Handlers {
	if now == nil {
		now = time.Now
	}
	return &Handlers{pool: pool, now: now}
}

func (h *Handlers) list(ctx context.Context, q *sqlcgen.Queries) ([]gen.ProviderAccount, error) {
	now := h.now()
	rows, err := q.ListProviderAccounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list provider accounts: %w", err)
	}
	pauses, err := q.ListActiveLimitPauses(ctx, now)
	if err != nil {
		return nil, fmt.Errorf("list pauses: %w", err)
	}
	budgets, err := usagestore.New(h.pool).Budgets(ctx, now)
	if err != nil {
		return nil, fmt.Errorf("read budgets: %w", err)
	}
	paused := map[string]bool{}
	for _, p := range pauses {
		paused[p.Account] = true
	}
	hasBudget, spent := map[string]bool{}, map[string]bool{}
	for _, b := range budgets {
		hasBudget[b.Account] = b.MonthlyMicros != nil || b.DailyMicros != nil
		spent[b.Account] = b.Exceeded(now)
	}
	out := make([]gen.ProviderAccount, 0, len(rows))
	for _, r := range rows {
		info := engine.AccountInfo{
			Name: r.Name, Family: r.Family, Billing: r.Billing, ReservePercent: int(r.ReservePercent),
			PublicProjects: r.PublicProjects, QuotaObservedAt: r.QuotaObservedAt,
		}
		if r.QuotaLeftPercent != nil {
			v := int(*r.QuotaLeftPercent)
			info.QuotaLeft = &v
		}
		a := gen.ProviderAccount{
			Name: r.Name, Family: gen.ProviderFamily(r.Family), Billing: gen.ProviderBilling(r.Billing),
			ExtraUsage: r.ExtraUsage, ReservePercent: int(r.ReservePercent), PublicProjects: r.PublicProjects,
		}
		// An old reading counts as unknown, so the API shows none.
		if quota := info.Quota(now); quota != nil {
			a.QuotaLeftPercent, a.QuotaObservedAt = quota, r.QuotaObservedAt
		}
		// The block that applies to every run of the account: the project and the
		// family belong to a task, so the account is judged as if for a private project.
		reason := engine.Eligible(engine.Candidate{
			Account: &info, HasBudget: hasBudget[r.Name], Paused: paused[r.Name], BudgetSpent: spent[r.Name],
			ProjectPrivate: true, Now: now,
		})
		if reason != "" {
			s := gen.ProviderAccountBlockedBy(reason)
			a.BlockedBy = &s
		}
		out = append(out, a)
	}
	return out, nil
}

// ListProviderAccounts returns the accounts with the reason that blocks each.
func (h *Handlers) ListProviderAccounts(ctx context.Context, _ gen.ListProviderAccountsRequestObject) (gen.ListProviderAccountsResponseObject, error) {
	out, err := h.list(ctx, sqlcgen.New(h.pool))
	if err != nil {
		return nil, err
	}
	return gen.ListProviderAccounts200JSONResponse(out), nil
}

// ReplaceProviderAccounts replaces the list. The family of an account must fit
// the agent types that sign in with it, and an account a runner uses stays.
func (h *Handlers) ReplaceProviderAccounts(ctx context.Context, req gen.ReplaceProviderAccountsRequestObject) (gen.ReplaceProviderAccountsResponseObject, error) {
	body := *req.Body
	var out []gen.ProviderAccount
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		// One replace at a time: the capacities cannot change under the check.
		if err := q.LockProviderAccounts(ctx); err != nil {
			return fmt.Errorf("lock provider accounts: %w", err)
		}
		uses, err := q.ListCapacityAccountTypes(ctx)
		if err != nil {
			return fmt.Errorf("list account uses: %w", err)
		}
		var fields []gen.FieldError
		seen := map[string]bool{}
		names := make([]string, 0, len(body))
		for i, a := range body {
			field := fmt.Sprintf("[%d]", i)
			if seen[a.Name] {
				fields = append(fields, problem.Field(field+".name", gen.NotUnique))
			}
			seen[a.Name] = true
			names = append(names, a.Name)
			if a.ReservePercent < 0 || a.ReservePercent > 90 {
				fields = append(fields, problem.Field(field+".reserve_percent", gen.OutOfRange))
			}
			for _, u := range uses {
				if u.Account == a.Name && !provider.Fits(u.AgentType, string(a.Family)) {
					fields = append(fields, problem.FieldWithDetail(field+".family", gen.InvalidFormat,
						fmt.Sprintf("The agent type %s signs in with this account and needs the family %s.", u.AgentType, provider.DefaultFamily(u.AgentType))))
				}
			}
		}
		if len(fields) > 0 {
			return problem.Invalid(fields...)
		}
		for _, u := range uses {
			if !slices.Contains(names, u.Account) {
				return problem.InvalidState(fmt.Sprintf("The account %s is used by a runner and cannot be removed", u.Account))
			}
		}
		if err := q.DeleteProviderAccountsNotIn(ctx, names); err != nil {
			return fmt.Errorf("delete provider accounts: %w", err)
		}
		for _, a := range body {
			if err := q.UpsertProviderAccount(ctx, sqlcgen.UpsertProviderAccountParams{
				Name: a.Name, Family: string(a.Family), Billing: string(a.Billing), ExtraUsage: a.ExtraUsage,
				ReservePercent: int32(a.ReservePercent), PublicProjects: a.PublicProjects, //nolint:gosec // The schema limits it to 90.
			}); err != nil {
				return fmt.Errorf("store provider account %s: %w", a.Name, err)
			}
		}
		out, err = h.list(ctx, q)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.ReplaceProviderAccounts200JSONResponse(out), nil
}
