// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"
	"errors"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func usageReporterToAPI(r auth.UsageReporter) gen.UsageReporter {
	return gen.UsageReporter{
		Id: r.ID, Name: r.Name, Account: r.Account, AgentType: gen.AgentType(r.AgentType),
		LastReportAt: r.LastReportAt, CreatedAt: r.CreatedAt,
	}
}

// ListUsageReporters lists the computers of the signed-in user that report usage.
func (s Server) ListUsageReporters(ctx context.Context, _ gen.ListUsageReportersRequestObject) (gen.ListUsageReportersResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.Auth.ListUsageReporters(ctx, u)
	if err != nil {
		return nil, ErrInternal.WithCause(err)
	}
	items := make([]gen.UsageReporter, 0, len(list))
	for _, r := range list {
		items = append(items, usageReporterToAPI(r))
	}
	return gen.ListUsageReporters200JSONResponse{Items: items}, nil
}

// CreateUsageReporter adds a computer and makes its token.
func (s Server) CreateUsageReporter(ctx context.Context, req gen.CreateUsageReporterRequestObject) (gen.CreateUsageReporterResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	tok, row, err := s.Auth.CreateUsageReporter(ctx, u, req.Body.Name, req.Body.Account)
	switch {
	case errors.Is(err, auth.ErrReporterLimit):
		e := *ErrTokenLimit
		e.Title = "The limit of computers that report usage is reached"
		return nil, &e
	case errors.Is(err, auth.ErrReporterName):
		return nil, problem.Invalid(problem.Field("name", gen.InvalidFormat))
	case errors.Is(err, auth.ErrReporterAccount):
		return nil, problem.Invalid(problem.Field("account", gen.UnknownProviderAccount))
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	return gen.CreateUsageReporter201JSONResponse{Reporter: usageReporterToAPI(row), Token: tok}, nil
}

// RevokeUsageReporter ends the token of a computer of the signed-in user.
func (s Server) RevokeUsageReporter(ctx context.Context, req gen.RevokeUsageReporterRequestObject) (gen.RevokeUsageReporterResponseObject, error) {
	if s.Auth == nil {
		return nil, ErrNotImplemented
	}
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	switch err := s.Auth.RevokeUsageReporter(ctx, u, req.ReporterId); {
	case errors.Is(err, auth.ErrReporterNotFound):
		return nil, ErrNotFound
	case err != nil:
		return nil, ErrInternal.WithCause(err)
	}
	return gen.RevokeUsageReporter204Response{}, nil
}
