// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
)

// Programs are the values of --provider: the agent programs an account signs in with.
var Programs = []string{"claude", "codex", "antigravity", "opencode"}

// FamilyOf returns the model family of an account of a program, or an error that lists the programs.
func FamilyOf(program string) (gen.ProviderFamily, error) {
	for _, p := range Programs {
		if p == program {
			return gen.ProviderFamily(provider.DefaultFamily(program)), nil
		}
	}
	return "", fmt.Errorf("the provider %q is not one of %s", program, strings.Join(Programs, ", "))
}

// BillingOf returns the billing of a kind of account: subscription or api.
func BillingOf(kind string) (gen.ProviderBilling, error) {
	switch kind {
	case "subscription":
		return gen.ProviderBillingSubscription, nil
	case "api":
		return gen.ProviderBillingApi, nil
	}
	return "", fmt.Errorf("the kind %q is neither subscription nor api", kind)
}

func accountPath(name string) string { return "/provider-accounts/" + url.PathEscape(name) }

// ListProviderAccounts returns the provider accounts with their limits, usage and runners.
func (c *Client) ListProviderAccounts(ctx context.Context) ([]gen.ProviderAccount, error) {
	var out gen.ProviderAccountList
	err := c.do(ctx, http.MethodGet, "/provider-accounts", nil, nil, &out)
	return out.Items, err
}

// CreateProviderAccount adds a provider account.
func (c *Client) CreateProviderAccount(ctx context.Context, in gen.ProviderAccountWrite) (gen.ProviderAccount, error) {
	var out gen.ProviderAccount
	err := c.do(ctx, http.MethodPost, "/provider-accounts", nil, in, &out)
	return out, err
}

// UpdateProviderAccount changes the fields of a provider account that are set.
func (c *Client) UpdateProviderAccount(ctx context.Context, name string, in gen.ProviderAccountPatch) (gen.ProviderAccount, error) {
	var out gen.ProviderAccount
	err := c.do(ctx, http.MethodPatch, accountPath(name), nil, in, &out)
	return out, err
}

// DeleteProviderAccount removes a provider account. detach takes it off every runner in the same step.
// Without it the server refuses the removal while a runner uses the account.
func (c *Client) DeleteProviderAccount(ctx context.Context, name string, detach bool) error {
	var q url.Values
	if detach {
		q = url.Values{"detach": {"true"}}
	}
	return c.do(ctx, http.MethodDelete, accountPath(name), q, nil, nil)
}

// AttachProviderAccount puts an account on a runner. replace takes the place of the account the runner holds.
func (c *Client) AttachProviderAccount(ctx context.Context, name string, runnerID uuid.UUID, replace bool) (gen.ProviderAccountRunner, error) {
	var q url.Values
	if replace {
		q = url.Values{"replace": {"true"}}
	}
	var out gen.ProviderAccountRunner
	err := c.do(ctx, http.MethodPut, accountPath(name)+"/runners/"+runnerID.String(), q, nil, &out)
	return out, err
}

// DetachProviderAccount takes an account off a runner.
func (c *Client) DetachProviderAccount(ctx context.Context, name string, runnerID uuid.UUID) error {
	return c.do(ctx, http.MethodDelete, accountPath(name)+"/runners/"+runnerID.String(), nil, nil, nil)
}

// FindRunnerRecord returns the runner a person names by ID or by name, by the rule of find.
func (c *Client) FindRunnerRecord(ctx context.Context, ref string) (gen.Runner, error) {
	return find(ctx, "runner", ref, c.ListRunners, func(r gen.Runner) (uuid.UUID, string) { return r.Id, r.Name })
}

// RunnerID returns the ID of the runner a person names, by the rule of
// FindRunnerRecord. An ID passes through without a lookup, so it also names a
// runner that is deleted.
func (c *Client) RunnerID(ctx context.Context, ref string) (uuid.UUID, error) {
	if id, err := uuid.Parse(strings.TrimSpace(ref)); err == nil {
		return id, nil
	}
	r, err := c.FindRunnerRecord(ctx, ref)
	return r.Id, err
}

// AddedProviderAccount is the result of adding an account: the account as the server has it
// after the runners were put on, and for each of them the state of its host.
type AddedProviderAccount struct {
	Account gen.ProviderAccount         `json:"account"`
	Runners []gen.ProviderAccountRunner `json:"runners"`
}

// AddProviderAccount creates an account and puts it on each runner, named by ID or name. The runners
// are looked up first, so a wrong name fails before the account is made.
func (c *Client) AddProviderAccount(ctx context.Context, in gen.ProviderAccountWrite, runners []string) (AddedProviderAccount, error) {
	ids := make([]uuid.UUID, 0, len(runners))
	for _, ref := range runners {
		r, err := c.FindRunnerRecord(ctx, ref)
		if err != nil {
			return AddedProviderAccount{}, err
		}
		ids = append(ids, r.Id)
	}
	if _, err := c.CreateProviderAccount(ctx, in); err != nil {
		return AddedProviderAccount{}, err
	}
	out := AddedProviderAccount{Runners: []gen.ProviderAccountRunner{}}
	for _, id := range ids {
		r, err := c.AttachProviderAccount(ctx, in.Name, id, false)
		if err != nil {
			return out, fmt.Errorf("the account %s is added, but not on the runner %s: %w", in.Name, id, err)
		}
		out.Runners = append(out.Runners, r)
	}
	all, err := c.ListProviderAccounts(ctx)
	if err != nil {
		return out, err
	}
	for _, a := range all {
		if a.Name == in.Name {
			out.Account = a
		}
	}
	return out, nil
}

// ProgramMissing reports whether the last report of the runner lacks the agent program.
func ProgramMissing(s gen.RunnerSignIn) bool {
	return s.Reason != nil && *s.Reason == string(gen.ProgramMissing)
}

// SignInText is the sign-in state as a person reads it. While the server waits for the runner, the stored
// state is an old one, so it says checking.
func SignInText(s gen.RunnerSignIn) string {
	if ProgramMissing(s) {
		return "program_missing (install the program on the runner)"
	}
	if s.Checking {
		return "checking"
	}
	if s.State == gen.RunnerSignInStateSignedOut && s.Reason != nil && *s.Reason == "incomplete_credentials" {
		return "signed_out (incomplete Codex credentials)"
	}
	return string(s.State)
}

// SignInHint returns the command a person runs on the host of a runner to sign in, or the empty text when
// the host is signed in, its state is being checked or its program has no command.
func SignInHint(r gen.ProviderAccountRunner) string {
	if ProgramMissing(r.SignIn) || r.SignIn.Checking || r.SignIn.State == gen.RunnerSignInStateSignedIn || r.SignInCommand == nil {
		return ""
	}
	return *r.SignInCommand
}
