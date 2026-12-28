// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func apiTokenToAPI(t auth.APIToken) gen.ApiToken {
	return gen.ApiToken{Access: t.Access, Id: t.ID, Name: t.Name, ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt, CreatedAt: t.CreatedAt}
}

// ListAPITokens lists the API tokens of the signed-in user.
func (s Server) ListAPITokens(ctx context.Context, _ gen.ListAPITokensRequestObject) (gen.ListAPITokensResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	tokens, err := s.Auth.ListAPITokens(ctx, u)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	items := make([]gen.ApiToken, 0, len(tokens))
	for _, t := range tokens {
		items = append(items, apiTokenToAPI(t))
	}
	return gen.ListAPITokens200JSONResponse{Items: items}, nil
}

// CreateAPIToken makes an API token for the signed-in user.
func (s Server) CreateAPIToken(ctx context.Context, req gen.CreateAPITokenRequestObject) (gen.CreateAPITokenResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	var days *int
	if d := req.Body.ExpiresInDays; d != nil {
		v := int(*d)
		days = &v
	}
	access := gen.AccessFull
	if req.Body.Access != nil {
		access = *req.Body.Access
	}
	tok, row, err := s.Auth.CreateAPIToken(ctx, u, req.Body.Name, days, access)
	switch {
	case errors.Is(err, auth.ErrTokenAccess):
		return nil, problem.Invalid(problem.Field("access", gen.InvalidFormat))
	case errors.Is(err, auth.ErrTokenLimit):
		return nil, ErrTokenLimit
	case errors.Is(err, auth.ErrTokenName):
		return nil, problem.Invalid(problem.Field("name", gen.InvalidFormat))
	case errors.Is(err, auth.ErrTokenExpiry):
		return nil, problem.Invalid(problem.Field("expires_in_days", gen.OutOfRange))
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	return gen.CreateAPIToken201JSONResponse{ApiToken: apiTokenToAPI(row), Token: tok}, nil
}

// DeleteAPIToken revokes an API token of the signed-in user.
func (s Server) DeleteAPIToken(ctx context.Context, req gen.DeleteAPITokenRequestObject) (gen.DeleteAPITokenResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	switch err := s.Auth.DeleteAPIToken(ctx, u, req.TokenId); {
	case errors.Is(err, auth.ErrTokenNotFound):
		return nil, ErrNotFound
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	return gen.DeleteAPIToken204Response{}, nil
}

// GetCurrentAPIToken returns only the access of the authenticated token.
func (s Server) GetCurrentAPIToken(ctx context.Context, _ gen.GetCurrentAPITokenRequestObject) (gen.GetCurrentAPITokenResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	if _, ok := auth.APITokenFrom(ctx); !ok {
		return nil, &problem.Error{Code: gen.NotFound, Title: "This request has no API token"}
	}
	return gen.GetCurrentAPIToken200JSONResponse{Access: auth.APITokenAccess(ctx)}, nil
}
