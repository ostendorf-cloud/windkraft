// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// sessionUser returns the user of the request when it came with a session. A
// request with an API token gets ErrSessionRequired: no token mints or revokes
// tokens.
func sessionUser(ctx context.Context) (auth.User, error) {
	if _, ok := auth.APITokenFrom(ctx); ok {
		return auth.User{}, ErrSessionRequired
	}
	u, ok := auth.UserFrom(ctx)
	if !ok {
		return auth.User{}, ErrUnauthenticated
	}
	return u, nil
}

func apiTokenToAPI(t auth.APIToken) gen.ApiToken {
	return gen.ApiToken{Id: t.ID, Name: t.Name, ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt, CreatedAt: t.CreatedAt}
}

// ListApiTokens lists the API tokens of the signed-in user.
func (s Server) ListApiTokens(ctx context.Context, _ gen.ListApiTokensRequestObject) (gen.ListApiTokensResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	u, err := sessionUser(ctx)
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
	return gen.ListApiTokens200JSONResponse{Items: items}, nil
}

// CreateApiToken makes an API token for the signed-in user.
func (s Server) CreateApiToken(ctx context.Context, req gen.CreateApiTokenRequestObject) (gen.CreateApiTokenResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	u, err := sessionUser(ctx)
	if err != nil {
		return nil, err
	}
	var days *int
	if d := req.Body.ExpiresInDays; d != nil {
		v := int(*d)
		days = &v
	}
	tok, row, err := s.Auth.CreateAPIToken(ctx, u, req.Body.Name, days)
	switch {
	case errors.Is(err, auth.ErrTokenLimit):
		return nil, ErrTokenLimit
	case errors.Is(err, auth.ErrTokenName):
		return nil, problem.Invalid(problem.Field("name", gen.InvalidFormat))
	case errors.Is(err, auth.ErrTokenExpiry):
		return nil, problem.Invalid(problem.Field("expires_in_days", gen.OutOfRange))
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	return gen.CreateApiToken201JSONResponse{ApiToken: apiTokenToAPI(row), Token: tok}, nil
}

// DeleteApiToken revokes an API token of the signed-in user.
func (s Server) DeleteApiToken(ctx context.Context, req gen.DeleteApiTokenRequestObject) (gen.DeleteApiTokenResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	u, err := sessionUser(ctx)
	if err != nil {
		return nil, err
	}
	switch err := s.Auth.DeleteAPIToken(ctx, u, req.TokenId); {
	case errors.Is(err, auth.ErrTokenNotFound):
		return nil, ErrNotFound
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	return gen.DeleteApiToken204Response{}, nil
}
