// SPDX-License-Identifier: Elastic-2.0

// Package agentprofile serves the agent profiles: which agent and model an
// agent step runs.
package agentprofile

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

const nameConstraint = "agent_profiles_name_key"

// Handlers implements the agent profile operations of the contract.
type Handlers struct {
	pool *pgxpool.Pool
}

// NewHandlers returns the handlers on a pool.
func NewHandlers(pool *pgxpool.Pool) *Handlers { return &Handlers{pool: pool} }

func toAPI(p sqlcgen.AgentProfile) gen.AgentProfile {
	args := p.Arguments
	if args == nil {
		args = []string{}
	}
	return gen.AgentProfile{
		Id: p.ID, Name: p.Name, AgentType: gen.AgentType(p.AgentType), Model: p.Model,
		Arguments: args, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

func argumentsOf(w *gen.AgentProfileWrite) []string {
	if w.Arguments == nil {
		return []string{}
	}
	return *w.Arguments
}

// ListAgentProfiles returns a page of profiles ordered by name.
func (h *Handlers) ListAgentProfiles(ctx context.Context, req gen.ListAgentProfilesRequestObject) (gen.ListAgentProfilesResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	name, id := cursor.After()
	rows, err := sqlcgen.New(h.pool).ListAgentProfiles(ctx, sqlcgen.ListAgentProfilesParams{
		AfterName: name, AfterID: id, PageSize: page.Fetch(size),
	})
	if err != nil {
		return nil, fmt.Errorf("list agent profiles: %w", err)
	}
	rows, next := page.Cut(rows, size, func(p sqlcgen.AgentProfile) page.Cursor { return page.Cursor{Name: p.Name, ID: p.ID} })
	items := make([]gen.AgentProfile, 0, len(rows))
	for _, r := range rows {
		items = append(items, toAPI(r))
	}
	return gen.ListAgentProfiles200JSONResponse{Items: items, NextCursor: next}, nil
}

// CreateAgentProfile creates a profile with a unique name.
func (h *Handlers) CreateAgentProfile(ctx context.Context, req gen.CreateAgentProfileRequestObject) (gen.CreateAgentProfileResponseObject, error) {
	row, err := sqlcgen.New(h.pool).CreateAgentProfile(ctx, sqlcgen.CreateAgentProfileParams{
		Name: req.Body.Name, AgentType: string(req.Body.AgentType), Model: req.Body.Model, Arguments: argumentsOf(req.Body),
	})
	if db.IsUniqueViolation(err, nameConstraint) {
		return nil, nameInUse(err)
	}
	if err != nil {
		return nil, fmt.Errorf("create agent profile: %w", err)
	}
	return gen.CreateAgentProfile201JSONResponse(toAPI(row)), nil
}

// GetAgentProfile returns one profile.
func (h *Handlers) GetAgentProfile(ctx context.Context, req gen.GetAgentProfileRequestObject) (gen.GetAgentProfileResponseObject, error) {
	row, err := sqlcgen.New(h.pool).GetAgentProfile(ctx, req.AgentProfileId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get agent profile: %w", err)
	}
	return gen.GetAgentProfile200JSONResponse(toAPI(row)), nil
}

// ReplaceAgentProfile replaces a profile. The name cannot change while a
// workflow names it.
func (h *Handlers) ReplaceAgentProfile(ctx context.Context, req gen.ReplaceAgentProfileRequestObject) (gen.ReplaceAgentProfileResponseObject, error) {
	var out sqlcgen.AgentProfile
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		current, err := q.GetAgentProfileForUpdate(ctx, req.AgentProfileId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock agent profile: %w", err)
		}
		if current.Name != req.Body.Name {
			used, err := q.CountWorkflowsNamingAgentProfile(ctx, current.Name)
			if err != nil {
				return fmt.Errorf("count workflows naming the profile: %w", err)
			}
			if used > 0 {
				return problem.Invalid(problem.Field("name", gen.InUse))
			}
		}
		out, err = q.UpdateAgentProfile(ctx, sqlcgen.UpdateAgentProfileParams{
			ID: req.AgentProfileId, Name: req.Body.Name, AgentType: string(req.Body.AgentType),
			Model: req.Body.Model, Arguments: argumentsOf(req.Body),
		})
		if db.IsUniqueViolation(err, nameConstraint) {
			return nameInUse(err)
		}
		if err != nil {
			return fmt.Errorf("update agent profile: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.ReplaceAgentProfile200JSONResponse(toAPI(out)), nil
}

func nameInUse(cause error) error {
	return problem.Invalid(problem.Field("name", gen.NotUnique)).WithCause(cause)
}
