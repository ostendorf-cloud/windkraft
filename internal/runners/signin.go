// SPDX-License-Identifier: Elastic-2.0

package runners

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

// SignInHub is what the sign-in operations need of the runner hub. A hub that does
// not implement it has no sign-in: the operations answer 422.
type SignInHub interface {
	SignInChecker
	StartSignIn(runnerID uuid.UUID, agentType gen.AgentType, account, login string) (runnerhub.SignIn, error)
	GetSignIn(runnerID, id uuid.UUID) (runnerhub.SignIn, bool)
	CancelSignIn(runnerID, id uuid.UUID) (runnerhub.SignIn, bool)
}

// SignInChecker asks a runner for its sign-in state and tells whether the answer is still out.
type SignInChecker interface {
	RequestSignInCheck(runnerID uuid.UUID) error
	SignInChecking(runnerID uuid.UUID) bool
}

// checking tells whether the server waits for the sign-in state of a runner.
func (h *Handlers) checking(id uuid.UUID) bool {
	hub, ok := h.hub.(SignInChecker)
	return ok && hub.SignInChecking(id)
}

// askSignIn asks a runner for its sign-in state and marks it in the answer. A runner that is not
// connected, or too old to report, cannot be asked: it reports when it connects.
func (h *Handlers) askSignIn(out *gen.Runner) {
	hub, ok := h.hub.(SignInChecker)
	if !ok {
		return
	}
	_ = hub.RequestSignInCheck(out.Id)
	checking := hub.SignInChecking(out.Id)
	for i := range out.Capacity {
		out.Capacity[i].SignIn.Checking = checking
	}
}

// gainedAccount tells whether a capacity is new or has an account it did not have before.
func gainedAccount(before []sqlcgen.RunnerCapacity, after []gen.RunnerCapacityState) bool {
	had := make(map[string]bool, len(before))
	for _, c := range before {
		had[c.AgentType+"/"+deref(c.Account)] = true
	}
	for _, c := range after {
		if !had[string(c.AgentType)+"/"+deref(c.Account)] {
			return true
		}
	}
	return false
}

// noStoreValue is the Cache-Control of every sign-in answer: a link and a code are never cached.
var noStoreValue = "no-store"

// signInToAPI maps the stored sign-in state of a capacity.
func signInToAPI(c sqlcgen.RunnerCapacity, checking bool) gen.RunnerSignIn {
	out := gen.RunnerSignIn{State: gen.RunnerSignInState(c.SignInState), EndsAt: c.SignInEndsAt, Reason: c.SignInReason, CheckedAt: c.SignInCheckedAt, Checking: checking}
	if c.SignInKind != nil {
		k := gen.RunnerSignInKind(*c.SignInKind)
		out.Kind = &k
	}
	return out
}

func signInToResponse(s runnerhub.SignIn) gen.SignIn {
	out := gen.SignIn{Id: s.ID, AgentType: s.AgentType, Account: s.Account, State: gen.SignInProgress(s.State), ExpiresAt: s.ExpiresAt}
	if s.URL != "" {
		out.Url = &s.URL
	}
	if s.UserCode != "" {
		out.UserCode = &s.UserCode
	}
	if s.Reason != "" {
		out.Reason = &s.Reason
	}
	return out
}

// errNoSignIn is the answer for a runner or an agent type without a sign-in from the app.
func errNoSignIn(detail string) error {
	return &problem.Error{Code: gen.ValidationFailed, Status: http.StatusUnprocessableEntity, Title: "The runner has no sign-in from the app for this agent type", Detail: detail}
}

func (h *Handlers) signInHub() (SignInHub, error) {
	hub, ok := h.hub.(SignInHub)
	if !ok || hub == nil {
		return nil, errNoSignIn("This server has no connection to runners.")
	}
	return hub, nil
}

// requireRunner answers not found for a runner that does not exist.
func (h *Handlers) requireRunner(ctx context.Context, id uuid.UUID) error {
	if _, err := sqlcgen.New(h.pool).GetRunner(ctx, id); err != nil {
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		return err
	}
	return nil
}

// mapSignInError turns an error of the hub into a problem.
func mapSignInError(err error) error {
	switch {
	case errors.Is(err, engine.ErrRunnerGone):
		return problem.Conflict("The runner is not connected")
	case errors.Is(err, runnerhub.ErrSignInBusy):
		return problem.Conflict("A sign-in of this account runs already")
	case errors.Is(err, runnerhub.ErrSignInUnsupported):
		return errNoSignIn("Only Codex signs in from the app, and only on a runner that reports its sign-in state. Run the sign-in command of the program on the host.")
	}
	return err
}

// CheckRunnerSignIn asks a runner to read its sign-in state again.
func (h *Handlers) CheckRunnerSignIn(ctx context.Context, req gen.CheckRunnerSignInRequestObject) (gen.CheckRunnerSignInResponseObject, error) {
	if err := h.requireRunner(ctx, req.RunnerId); err != nil {
		return nil, err
	}
	hub, err := h.signInHub()
	if err != nil {
		return nil, err
	}
	if err := hub.RequestSignInCheck(req.RunnerId); err != nil {
		return nil, mapSignInError(err)
	}
	return gen.CheckRunnerSignIn202Response{Headers: gen.CheckRunnerSignIn202ResponseHeaders{CacheControl: &noStoreValue}}, nil
}

// signInAccount finds the account a sign-in is for and its login directory. Without a name it is
// the account with the default login, which may be none.
func (h *Handlers) signInAccount(ctx context.Context, runnerID uuid.UUID, body *gen.SignInStart) (account, login string, err error) {
	rows, err := sqlcgen.New(h.pool).ListTypeCapacities(ctx, sqlcgen.ListTypeCapacitiesParams{RunnerID: runnerID, AgentType: string(body.AgentType)})
	if err != nil {
		return "", "", fmt.Errorf("list the accounts of the runner: %w", err)
	}
	for _, r := range rows {
		if (body.Account == nil && r.Login == "") || (body.Account != nil && deref(r.Account) == *body.Account) {
			return deref(r.Account), r.Login, nil
		}
	}
	if body.Account != nil {
		return "", "", errNoSignIn("The runner does not have this account.")
	}
	return "", "", nil
}

// StartRunnerSignIn starts the sign-in of an agent program on the host of a runner.
func (h *Handlers) StartRunnerSignIn(ctx context.Context, req gen.StartRunnerSignInRequestObject) (gen.StartRunnerSignInResponseObject, error) {
	if err := h.requireRunner(ctx, req.RunnerId); err != nil {
		return nil, err
	}
	hub, err := h.signInHub()
	if err != nil {
		return nil, err
	}
	account, login, err := h.signInAccount(ctx, req.RunnerId, req.Body)
	if err != nil {
		return nil, err
	}
	s, err := hub.StartSignIn(req.RunnerId, req.Body.AgentType, account, login)
	if err != nil {
		return nil, mapSignInError(err)
	}
	return gen.StartRunnerSignIn201JSONResponse{Body: signInToResponse(s), Headers: gen.StartRunnerSignIn201ResponseHeaders{CacheControl: &noStoreValue}}, nil
}

// GetRunnerSignIn returns a sign-in.
func (h *Handlers) GetRunnerSignIn(ctx context.Context, req gen.GetRunnerSignInRequestObject) (gen.GetRunnerSignInResponseObject, error) {
	if err := h.requireRunner(ctx, req.RunnerId); err != nil {
		return nil, err
	}
	hub, err := h.signInHub()
	if err != nil {
		return nil, err
	}
	s, ok := hub.GetSignIn(req.RunnerId, req.SignInId)
	if !ok {
		return nil, problem.ErrNotFound
	}
	return gen.GetRunnerSignIn200JSONResponse{Body: signInToResponse(s), Headers: gen.GetRunnerSignIn200ResponseHeaders{CacheControl: &noStoreValue}}, nil
}

// CancelRunnerSignIn ends a sign-in.
func (h *Handlers) CancelRunnerSignIn(ctx context.Context, req gen.CancelRunnerSignInRequestObject) (gen.CancelRunnerSignInResponseObject, error) {
	if err := h.requireRunner(ctx, req.RunnerId); err != nil {
		return nil, err
	}
	hub, err := h.signInHub()
	if err != nil {
		return nil, err
	}
	s, ok := hub.CancelSignIn(req.RunnerId, req.SignInId)
	if !ok {
		return nil, problem.ErrNotFound
	}
	return gen.CancelRunnerSignIn200JSONResponse{Body: signInToResponse(s), Headers: gen.CancelRunnerSignIn200ResponseHeaders{CacheControl: &noStoreValue}}, nil
}
