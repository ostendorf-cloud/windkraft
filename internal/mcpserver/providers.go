// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

type (
	providerAddIn struct {
		Name           string   `json:"name" jsonschema:"the name of the account, such as simon-max: lowercase letters, digits, dots, dashes and underscores"`
		Provider       string   `json:"provider" jsonschema:"the agent program: claude, codex, antigravity or opencode"`
		Kind           string   `json:"kind,omitempty" jsonschema:"subscription (default) or api"`
		Reserve        *int     `json:"reserve,omitempty" jsonschema:"the share of the limit that stays unused, 0 to 90, default 20"`
		PublicProjects bool     `json:"public_projects,omitempty" jsonschema:"let the account serve public projects"`
		Runners        []string `json:"runners,omitempty" jsonschema:"runners to put the account on, by name or ID"`
	}
	providerUpdateIn struct {
		Name           string  `json:"name" jsonschema:"the name of the account"`
		NewName        *string `json:"new_name,omitempty" jsonschema:"a new name of the account; a name of another account or of earlier records is refused"`
		Provider       *string `json:"provider,omitempty" jsonschema:"the agent program: claude, codex, antigravity or opencode"`
		Kind           *string `json:"kind,omitempty" jsonschema:"subscription or api"`
		Reserve        *int    `json:"reserve,omitempty" jsonschema:"the share of the limit that stays unused, 0 to 90"`
		PublicProjects *bool   `json:"public_projects,omitempty"`
	}
	providerRemoveIn struct {
		Name   string `json:"name" jsonschema:"the name of the account"`
		Detach bool   `json:"detach,omitempty" jsonschema:"take the account off every runner in the same step"`
	}
	providerAttachIn struct {
		Name    string `json:"name" jsonschema:"the name of the account"`
		Runner  string `json:"runner" jsonschema:"the name or the ID of the runner"`
		Replace bool   `json:"replace,omitempty" jsonschema:"replace the account on the default login of this program, or its only account when none is there; the replaced account is taken off the runner"`
	}
	providerDetachIn struct {
		Name   string `json:"name" jsonschema:"the name of the account"`
		Runner string `json:"runner" jsonschema:"the name or the ID of the runner"`
	}
)

func (s *Server) addProviderTools(readOnly, writes, destructive mcp.ToolAnnotations) {
	add(s, "list_provider_accounts", "List the provider accounts with their limits, tokens used and runners. The reason program_missing means install the program before signing in. Signed-out accounts wait for sign-in.", readOnly, s.providersList)
	add(s, "add_provider_account", "Add a provider account, and put it on runners. No login passes through Windkraft: a host that is not signed in needs its sign-in command, which the result names.", writes, s.providerAdd)
	add(s, "update_provider_account", "Rename a provider account, or change its program, kind, reserve or public projects. A rename takes usage, limits, budgets, runners, workflows and settings along, and running work goes on.", writes, s.providerUpdate)
	add(s, "remove_provider_account", "Remove a provider account. It is refused while a runner uses it, unless detach is true: that takes it off every runner in the same step. It is always refused while a workflow or a setting names it, and nothing changes then.", destructive, s.providerRemove)
	add(s, "attach_provider_account", "Put a provider account on a runner. A runner holds several accounts of Claude Code and of Codex, each with a sign-in of its own, and one of every other program. replace puts the account on the default login in place of the one there. When no account is there, the account takes the place of the only account of the program, which is taken off the runner.", writes, s.providerAttach)
	add(s, "detach_provider_account", "Take a provider account off a runner.", destructive, s.providerDetach)
}

func (s *Server) providersList(ctx context.Context, _ noInput) (any, error) {
	list, err := s.c.ListProviderAccounts(ctx)
	if list == nil {
		list = []gen.ProviderAccount{}
	}
	return list, err
}

// signInHints names the command each host that is not signed in needs.
func signInHints(runners []gen.ProviderAccountRunner) []string {
	hints := []string{}
	for _, r := range runners {
		if c := cli.SignInHint(r); c != "" {
			hints = append(hints, fmt.Sprintf("on the host of %s run: %s", r.RunnerName, c))
		}
	}
	return hints
}

func (s *Server) providerAdd(ctx context.Context, in providerAddIn) (any, error) {
	family, err := cli.FamilyOf(in.Provider)
	if err != nil {
		return nil, err
	}
	kind := in.Kind
	if kind == "" {
		kind = "subscription"
	}
	billing, err := cli.BillingOf(kind)
	if err != nil {
		return nil, err
	}
	reserve := 20
	if in.Reserve != nil {
		reserve = *in.Reserve
	}
	added, err := s.c.AddProviderAccount(ctx, gen.ProviderAccountWrite{Name: in.Name, Family: family, Billing: billing, ReservePercent: reserve, PublicProjects: in.PublicProjects}, in.Runners)
	if err != nil {
		return nil, err
	}
	return struct {
		cli.AddedProviderAccount
		SignIn []string `json:"sign_in"`
	}{added, signInHints(added.Runners)}, nil
}

func (s *Server) providerUpdate(ctx context.Context, in providerUpdateIn) (any, error) {
	patch := gen.ProviderAccountPatch{Name: in.NewName, ReservePercent: in.Reserve, PublicProjects: in.PublicProjects}
	if in.Provider != nil {
		family, err := cli.FamilyOf(*in.Provider)
		if err != nil {
			return nil, err
		}
		patch.Family = &family
	}
	if in.Kind != nil {
		billing, err := cli.BillingOf(*in.Kind)
		if err != nil {
			return nil, err
		}
		patch.Billing = &billing
	}
	if patch == (gen.ProviderAccountPatch{}) {
		return nil, errors.New("give at least one of new_name, provider, kind, reserve and public_projects")
	}
	return s.c.UpdateProviderAccount(ctx, in.Name, patch)
}

func (s *Server) providerRemove(ctx context.Context, in providerRemoveIn) (any, error) {
	if err := s.c.DeleteProviderAccount(ctx, in.Name, in.Detach); err != nil {
		return nil, err
	}
	return map[string]string{"removed": in.Name}, nil
}

func (s *Server) providerAttach(ctx context.Context, in providerAttachIn) (any, error) {
	r, err := s.c.FindRunnerRecord(ctx, in.Runner)
	if err != nil {
		return nil, err
	}
	out, err := s.c.AttachProviderAccount(ctx, in.Name, r.Id, in.Replace)
	if err != nil {
		return nil, err
	}
	return struct {
		gen.ProviderAccountRunner
		SignIn []string `json:"sign_in"`
	}{out, signInHints([]gen.ProviderAccountRunner{out})}, nil
}

func (s *Server) providerDetach(ctx context.Context, in providerDetachIn) (any, error) {
	r, err := s.c.FindRunnerRecord(ctx, in.Runner)
	if err != nil {
		return nil, err
	}
	if err := s.c.DetachProviderAccount(ctx, in.Name, r.Id); err != nil {
		return nil, err
	}
	return map[string]string{"detached": in.Name, "runner": r.Name}, nil
}
