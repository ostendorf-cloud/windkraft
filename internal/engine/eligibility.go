// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"slices"
	"time"
)

// QuotaMaxAge is how long a quota reading of an account counts. An older
// reading counts as unknown.
const QuotaMaxAge = 6 * time.Hour

// Reason is why an account cannot take a run now.
type Reason string

// The reasons an account is not eligible, in the order they are checked.
const (
	ReasonBillingUnknown   Reason = "billing_unknown"
	ReasonAPIWithoutBudget Reason = "api_without_budget"
	ReasonLimitPause       Reason = "limit_pause"
	ReasonBudgetSpent      Reason = "budget_spent"
	ReasonBelowReserve     Reason = "below_reserve"
	ReasonPublicProject    Reason = "public_project"
	ReasonSameFamily       Reason = "same_family"
)

// Billing values of an account.
const (
	BillingSubscription = "subscription"
	BillingAPI          = "api"
	BillingUnknown      = "unknown"
)

// AccountInfo is what the scheduler knows of one provider account.
type AccountInfo struct {
	Name           string
	Family         string
	Billing        string
	ReservePercent int
	PublicProjects bool
	// QuotaLeft is the last reading in percent, nil when unknown.
	QuotaLeft       *int
	QuotaObservedAt *time.Time
}

// Quota returns the reading of the account when it is recent enough, else nil.
func (a AccountInfo) Quota(now time.Time) *int {
	if a.QuotaLeft == nil || a.QuotaObservedAt == nil || now.Sub(*a.QuotaObservedAt) > QuotaMaxAge {
		return nil
	}
	return a.QuotaLeft
}

// Candidate describes one run the scheduler would give to an account.
type Candidate struct {
	// Account is nil when the account has no row.
	Account *AccountInfo
	// HasBudget is true when the account has a monthly budget.
	HasBudget bool
	// Paused is true while a usage limit pause applies to the account and the agent type.
	Paused bool
	// BudgetSpent is true when the account spent its budget this month.
	BudgetSpent bool
	// ProjectPrivate is true when the repository of the project is private.
	ProjectPrivate bool
	// Independent is true for a step marked independent.
	Independent bool
	// FamilyRule is the setting independent_family.
	FamilyRule bool
	// WriterFamilies are the families that wrote on the task in steps that are not independent.
	WriterFamilies []string
	Now            time.Time
}

// Eligible returns the first reason that stops the account from taking the
// run, or the empty reason when it may take it.
func Eligible(c Candidate) Reason {
	a := c.Account
	switch {
	case a == nil || (a.Billing != BillingSubscription && a.Billing != BillingAPI):
		return ReasonBillingUnknown
	case a.Billing == BillingAPI && !c.HasBudget:
		return ReasonAPIWithoutBudget
	case c.Paused:
		return ReasonLimitPause
	case c.BudgetSpent:
		return ReasonBudgetSpent
	}
	if q := a.Quota(c.Now); q != nil && *q <= a.ReservePercent {
		return ReasonBelowReserve
	}
	switch {
	case !c.ProjectPrivate && !a.PublicProjects:
		return ReasonPublicProject
	case c.Independent && c.FamilyRule && slices.Contains(c.WriterFamilies, a.Family):
		return ReasonSameFamily
	}
	return ""
}

// movesTask tells whether a reason of an account justifies moving a waiting
// task to another runner. The limit, the reserve and the budget are states of
// the account, and so is its family: a runner with an account of another
// family can take the run. A reason of the project or of the billing an admin
// must settle does not move a task: another runner would meet it too.
func (r Reason) movesTask() bool {
	return r == ReasonLimitPause || r == ReasonBelowReserve || r == ReasonBudgetSpent || r == ReasonSameFamily
}
