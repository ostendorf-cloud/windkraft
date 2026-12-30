// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/provider"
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
	ReasonNotSignedIn      Reason = "not_signed_in"
	ReasonSignInKind       Reason = "sign_in_kind"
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

// Sign-in states and kinds a runner reports for the host of a capacity.
const (
	SignedIn  = "signed_in"
	SignedOut = "signed_out"

	SignInSubscription = "subscription"
	SignInAPIKey       = "api_key"
)

// AccountInfo is what the scheduler knows of one provider account.
type AccountInfo struct {
	Name           string
	Family         string
	Billing        string
	ReservePercent int
	PublicProjects bool
	// Limits are the last readings of the limits of the account: the five hour window, the week
	// and the limits of models.
	Limits []LimitReading
}

// LimitReading is one limit of an account as a runner reported it.
type LimitReading struct {
	Window string
	// LeftPercent is nil when the program showed no value. That counts as unknown, never as 0.
	LeftPercent *int
	// ResetsAt is when the window starts over, nil when the program did not say.
	ResetsAt   *time.Time
	ObservedAt time.Time
}

// otherModels starts the windows Antigravity reports for the models that are not from Google. They
// have a quota of their own, apart from the windows of the Gemini models.
const otherModels = "model:Claude and GPT models"

// limits tells whether a window limits a run of the model. An empty model is the default of the
// program.
func (a AccountInfo) limits(window, model string) bool {
	if a.Family != provider.Google {
		return true
	}
	other := strings.HasPrefix(model, "claude-") || strings.HasPrefix(model, "gpt-")
	return strings.HasPrefix(window, otherModels) == other
}

// Quota returns the lowest share left among the limits of the account that count for the model,
// else nil. A limit counts when it has a value, is not older than QuotaMaxAge and has not reset
// since it was read. Every window that covers the model limits a run, so the lowest one decides. A
// window without a value is unknown and does not count as zero.
func (a AccountInfo) Quota(now time.Time, model string) *int {
	var lowest *int
	for _, l := range a.Limits {
		if !a.limits(l.Window, model) || l.LeftPercent == nil || now.Sub(l.ObservedAt) > QuotaMaxAge || (l.ResetsAt != nil && !l.ResetsAt.After(now)) {
			continue
		}
		if lowest == nil || *l.LeftPercent < *lowest {
			v := *l.LeftPercent
			lowest = &v
		}
	}
	return lowest
}

// Candidate describes one run the scheduler would give to an account.
type Candidate struct {
	// Account is nil when the account has no row.
	Account *AccountInfo
	// HasBudget is true when the account has a daily or a monthly budget.
	HasBudget bool
	// SignInState and SignInKind are what the runner reported for the host of the capacity.
	// An empty or unknown state counts as not known and never blocks.
	SignInState string
	SignInKind  string
	// Paused is true while a usage limit pause applies to the account and the agent type.
	Paused bool
	// BudgetSpent is true when the account spent its daily or its monthly budget.
	BudgetSpent bool
	// ProjectPrivate is true when the repository of the project is private.
	ProjectPrivate bool
	// Independent is true for a step marked independent.
	Independent bool
	// FamilyRule is the setting independent_family.
	FamilyRule bool
	// WriterFamilies are the families that wrote on the task in steps that are not independent.
	WriterFamilies []string
	// Model is the model the choice names, empty for the default of the program.
	Model string
	Now   time.Time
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
	case c.SignInState == SignedOut:
		return ReasonNotSignedIn
	case signInKindMismatch(a.Billing, c.SignInState, c.SignInKind):
		return ReasonSignInKind
	case c.Paused:
		return ReasonLimitPause
	case c.BudgetSpent:
		return ReasonBudgetSpent
	}
	if q := a.Quota(c.Now, c.Model); q != nil && *q <= a.ReservePercent {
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

// signInKindMismatch tells whether the login of the host does not fit the billing of the
// account: an API key on a subscription account, or a subscription on an API account. A key in
// the environment of a host never stands in for a subscription and the other way round.
func signInKindMismatch(billing, state, kind string) bool {
	if state != SignedIn {
		return false
	}
	return (billing == BillingSubscription && kind == SignInAPIKey) || (billing == BillingAPI && kind == SignInSubscription)
}

// movesTask tells whether a reason of an account justifies moving a waiting
// task to another runner. The limit, the reserve and the budget are states of
// the account, and so is its family: a runner with an account of another
// family can take the run. The login of a host is a state of the runner, so another runner may
// be signed in. A reason of the project or of the billing an admin must settle does not move a
// task: another runner would meet it too.
func (r Reason) movesTask() bool {
	return r == ReasonLimitPause || r == ReasonBelowReserve || r == ReasonBudgetSpent || r == ReasonSameFamily ||
		r == ReasonNotSignedIn || r == ReasonSignInKind
}
