// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"testing"
	"time"
)

func TestEligible(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	ptr := func(v int) *int { return &v }
	at := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }

	// ready is an account that passes every rule on a private project.
	ready := func() *AccountInfo {
		return &AccountInfo{Name: "a", Family: "anthropic", Billing: BillingSubscription, ReservePercent: 20}
	}
	with := func(change func(*Candidate)) Candidate {
		c := Candidate{Account: ready(), ProjectPrivate: true, Now: now}
		change(&c)
		return c
	}

	tests := []struct {
		name string
		in   Candidate
		want Reason
	}{
		{"a ready account", with(func(*Candidate) {}), ""},
		{"no row", with(func(c *Candidate) { c.Account = nil }), ReasonBillingUnknown},
		{"billing unknown", with(func(c *Candidate) { c.Account.Billing = BillingUnknown }), ReasonBillingUnknown},
		{"api without a budget", with(func(c *Candidate) { c.Account.Billing = BillingAPI }), ReasonAPIWithoutBudget},
		{"api with a budget", with(func(c *Candidate) { c.Account.Billing = BillingAPI; c.HasBudget = true }), ""},
		{"signed out", with(func(c *Candidate) { c.SignInState = SignedOut }), ReasonNotSignedIn},
		{"signed in with a subscription on a subscription account", with(func(c *Candidate) { c.SignInState, c.SignInKind = SignedIn, SignInSubscription }), ""},
		{"an API key on a subscription account", with(func(c *Candidate) { c.SignInState, c.SignInKind = SignedIn, SignInAPIKey }), ReasonSignInKind},
		{"a subscription on an API account", with(func(c *Candidate) {
			c.Account.Billing, c.HasBudget, c.SignInState, c.SignInKind = BillingAPI, true, SignedIn, SignInSubscription
		}), ReasonSignInKind},
		{"an API key on an API account", with(func(c *Candidate) {
			c.Account.Billing, c.HasBudget, c.SignInState, c.SignInKind = BillingAPI, true, SignedIn, SignInAPIKey
		}), ""},
		{"sign-in unknown stays eligible", with(func(c *Candidate) { c.SignInState = "unknown" }), ""},
		{"no report stays eligible", with(func(c *Candidate) { c.SignInState, c.SignInKind = "", "" }), ""},
		{"signed out before the pause", with(func(c *Candidate) { c.SignInState, c.Paused = SignedOut, true }), ReasonNotSignedIn},
		{"billing before the sign-in", with(func(c *Candidate) { c.Account.Billing, c.SignInState = BillingUnknown, SignedOut }), ReasonBillingUnknown},
		{"limit pause", with(func(c *Candidate) { c.Paused = true }), ReasonLimitPause},
		{"budget spent", with(func(c *Candidate) { c.BudgetSpent = true }), ReasonBudgetSpent},
		{"quota at the reserve", with(func(c *Candidate) { c.Account.QuotaLeft, c.Account.QuotaObservedAt = ptr(20), at(time.Hour) }), ReasonBelowReserve},
		{"quota above the reserve", with(func(c *Candidate) { c.Account.QuotaLeft, c.Account.QuotaObservedAt = ptr(21), at(time.Hour) }), ""},
		{"quota unknown", with(func(c *Candidate) { c.Account.QuotaLeft = ptr(0) }), ""},
		{"an old reading counts as unknown", with(func(c *Candidate) {
			c.Account.QuotaLeft, c.Account.QuotaObservedAt = ptr(0), at(QuotaMaxAge+time.Minute)
		}), ""},
		{"public project without the right", with(func(c *Candidate) { c.ProjectPrivate = false }), ReasonPublicProject},
		{"public project with the right", with(func(c *Candidate) { c.ProjectPrivate = false; c.Account.PublicProjects = true }), ""},
		{"same family on an independent step", with(func(c *Candidate) {
			c.Independent, c.FamilyRule, c.WriterFamilies = true, true, []string{"anthropic"}
		}), ReasonSameFamily},
		{"other family on an independent step", with(func(c *Candidate) {
			c.Independent, c.FamilyRule, c.WriterFamilies = true, true, []string{"openai"}
		}), ""},
		{"same family on a step that is not independent", with(func(c *Candidate) {
			c.FamilyRule, c.WriterFamilies = true, []string{"anthropic"}
		}), ""},
		{"same family with the setting off", with(func(c *Candidate) {
			c.Independent, c.WriterFamilies = true, []string{"anthropic"}
		}), ""},
		{"both families wrote", with(func(c *Candidate) {
			c.Independent, c.FamilyRule, c.WriterFamilies = true, true, []string{"openai", "anthropic"}
		}), ReasonSameFamily},
		// The first reason in the order of the rules wins.
		{"billing before everything", with(func(c *Candidate) {
			c.Account.Billing, c.Paused, c.BudgetSpent, c.ProjectPrivate = BillingUnknown, true, true, false
		}), ReasonBillingUnknown},
		{"api budget before the pause", with(func(c *Candidate) { c.Account.Billing, c.Paused = BillingAPI, true }), ReasonAPIWithoutBudget},
		{"pause before the spent budget", with(func(c *Candidate) { c.Paused, c.BudgetSpent = true, true }), ReasonLimitPause},
		{"spent budget before the reserve", with(func(c *Candidate) {
			c.BudgetSpent, c.Account.QuotaLeft, c.Account.QuotaObservedAt = true, ptr(1), at(time.Minute)
		}), ReasonBudgetSpent},
		{"reserve before the project", with(func(c *Candidate) {
			c.ProjectPrivate, c.Account.QuotaLeft, c.Account.QuotaObservedAt = false, ptr(1), at(time.Minute)
		}), ReasonBelowReserve},
		{"project before the family", with(func(c *Candidate) {
			c.ProjectPrivate, c.Independent, c.FamilyRule, c.WriterFamilies = false, true, true, []string{"anthropic"}
		}), ReasonPublicProject},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Eligible(tt.in); got != tt.want {
				t.Errorf("Eligible = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReasonMovesTask(t *testing.T) {
	t.Parallel()
	for _, r := range []Reason{ReasonLimitPause, ReasonBelowReserve, ReasonBudgetSpent, ReasonSameFamily, ReasonNotSignedIn, ReasonSignInKind} {
		if !r.movesTask() {
			t.Errorf("%s does not move a task", r)
		}
	}
	for _, r := range []Reason{ReasonBillingUnknown, ReasonAPIWithoutBudget, ReasonPublicProject, ""} {
		if r.movesTask() {
			t.Errorf("%q moves a task", r)
		}
	}
}
