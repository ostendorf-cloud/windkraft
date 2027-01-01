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
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	// reading is one limit with a value, read d ago.
	reading := func(window string, left int, d time.Duration) LimitReading {
		return LimitReading{Window: window, LeftPercent: ptr(left), ObservedAt: ago(d)}
	}
	// unreadable is a limit the program showed no value for.
	unreadable := func(window string) LimitReading { return LimitReading{Window: window, ObservedAt: ago(time.Minute)} }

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
		{"quota at the reserve", with(func(c *Candidate) { c.Account.Limits = []LimitReading{reading("five_hour", 20, time.Hour)} }), ReasonBelowReserve},
		{"quota above the reserve", with(func(c *Candidate) { c.Account.Limits = []LimitReading{reading("five_hour", 21, time.Hour)} }), ""},
		{"quota unknown", with(func(c *Candidate) { c.Account.Limits = []LimitReading{unreadable("five_hour")} }), ""},
		{"an old reading counts as unknown", with(func(c *Candidate) {
			c.Account.Limits = []LimitReading{reading("five_hour", 0, QuotaMaxAge+time.Minute)}
		}), ""},
		{"the lowest window decides", with(func(c *Candidate) {
			c.Account.Limits = []LimitReading{reading("five_hour", 80, time.Minute), reading("week", 10, time.Minute)}
		}), ReasonBelowReserve},
		{"a model window below the reserve blocks", with(func(c *Candidate) {
			c.Account.Limits = []LimitReading{reading("five_hour", 80, time.Minute), reading("week", 70, time.Minute), reading("model:opus", 5, time.Minute)}
		}), ReasonBelowReserve},
		{"the spent Gemini week does not stop a Claude model of Antigravity", with(func(c *Candidate) {
			c.Account.Family, c.Model = "google", "claude-sonnet-5-5-medium"
			c.Account.Limits = []LimitReading{reading("week", 0, time.Minute), reading("model:Claude and GPT models weekly", 100, time.Minute)}
		}), ""},
		{"the spent Gemini week stops the default model of Antigravity", with(func(c *Candidate) {
			c.Account.Family = "google"
			c.Account.Limits = []LimitReading{reading("week", 0, time.Minute), reading("model:Claude and GPT models weekly", 100, time.Minute)}
		}), ReasonBelowReserve},
		{"the spent Claude quota of Antigravity stops only its models", with(func(c *Candidate) {
			c.Account.Family, c.Model = "google", "gemini-4-argon"
			c.Account.Limits = []LimitReading{reading("week", 60, time.Minute), reading("model:Claude and GPT models 5h", 0, time.Minute)}
		}), ""},
		{"the spent Claude quota of Antigravity stops a Claude model", with(func(c *Candidate) {
			c.Account.Family, c.Model = "google", "claude-opus-5-5-high"
			c.Account.Limits = []LimitReading{reading("week", 60, time.Minute), reading("model:Claude and GPT models 5h", 0, time.Minute)}
		}), ReasonBelowReserve},
		{"an unavailable window is not zero", with(func(c *Candidate) {
			c.Account.Limits = []LimitReading{unreadable("five_hour"), reading("week", 70, time.Minute)}
		}), ""},
		{"an unavailable window does not hide a low one", with(func(c *Candidate) {
			c.Account.Limits = []LimitReading{unreadable("five_hour"), reading("week", 10, time.Minute)}
		}), ReasonBelowReserve},
		{"a window that reset since the reading counts as unknown", with(func(c *Candidate) {
			reset := ago(time.Minute)
			l := reading("week", 0, time.Hour)
			l.ResetsAt = &reset
			c.Account.Limits = []LimitReading{l}
		}), ""},
		{"a window that resets later still counts", with(func(c *Candidate) {
			reset := now.Add(time.Hour)
			l := reading("week", 0, time.Minute)
			l.ResetsAt = &reset
			c.Account.Limits = []LimitReading{l}
		}), ReasonBelowReserve},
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
			c.BudgetSpent, c.Account.Limits = true, []LimitReading{reading("five_hour", 1, time.Minute)}
		}), ReasonBudgetSpent},
		{"reserve before the project", with(func(c *Candidate) {
			c.ProjectPrivate, c.Account.Limits = false, []LimitReading{reading("five_hour", 1, time.Minute)}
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

func TestCodexSessionWaitsForItsLoginWhenNoAlternativeIsAllowed(t *testing.T) {
	t.Parallel()
	for _, login := range []string{"", "second"} {
		blocked := &capacityState{agentType: "codex", account: "work", login: login, slots: 1, signIn: signInReport{state: SignedOut}}
		other := &capacityState{agentType: "codex", account: "other", login: "backup", slots: 1, signIn: signInReport{state: "signed_in"}}
		runner := &runnerState{connected: true, takesWork: true, further: true, types: map[string]bool{"codex": true}, capacities: []*capacityState{blocked, other}}
		pass := tick{accounts: map[string]AccountInfo{"work": {Name: "work", Family: "openai", Billing: BillingSubscription}, "other": {Name: "other", Family: "openai", Billing: BillingSubscription}}}
		p := placement{private: true, refs: []choiceRef{{agentType: "codex", account: "work"}}}
		options := func() []option { return pass.optionsOn(&p, []*runnerState{runner}) }
		if len(options()) != 0 {
			t.Fatal("started new work while signed out")
		}
		p.session = &liveSession{agentType: "codex", account: "work", login: login}
		if len(options()) != 0 {
			t.Fatal("resumed work while signed out")
		}
		p.refs[0].account = ""
		if got := options(); len(got) != 1 || got[0].account != "other" || got[0].resumes {
			t.Fatal("wrong fallback login")
		}
		p.refs[0].account = "work"
		blocked.signIn.state = "signed_in"
		if got := options(); len(got) != 1 || !got[0].resumes {
			t.Fatal("did not resume after sign-in")
		}
	}
}
