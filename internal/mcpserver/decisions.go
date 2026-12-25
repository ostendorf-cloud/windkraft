// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

type decisionsListIn struct {
	Project string   `json:"project,omitempty" jsonschema:"ID or name of a project: its records and the global ones. Without it, the records of all projects."`
	Query   string   `json:"query,omitempty" jsonschema:"words to search in the titles and texts"`
	Scope   string   `json:"scope,omitempty" jsonschema:"global or project"`
	Status  []string `json:"status,omitempty" jsonschema:"proposed, accepted, superseded or retired"`
	Limit   int      `json:"limit,omitempty" jsonschema:"page size, 1 to 200, default 50"`
	Cursor  string   `json:"cursor,omitempty" jsonschema:"the next_cursor of the page before"`
}

type decisionShowIn struct {
	ID string `json:"id" jsonschema:"ID of the record, from decisions_list"`
}

type projectConceptIn struct {
	Project string `json:"project" jsonschema:"ID or name of the project"`
}

func (s *Server) decisionsList(ctx context.Context, in decisionsListIn) (any, error) {
	filter := cli.DecisionFilter{Words: strings.TrimSpace(in.Query), Scope: in.Scope, Statuses: in.Status}
	if in.Project != "" {
		p, err := s.c.FindProject(ctx, in.Project)
		if err != nil {
			return nil, err
		}
		filter.Project = p.Id
	}
	limit := in.Limit
	if limit == 0 {
		limit = defaultLimit
	}
	return s.c.DecisionPage(ctx, filter, limit, in.Cursor)
}

func (s *Server) decisionShow(ctx context.Context, in decisionShowIn) (any, error) {
	id, err := uuid.Parse(in.ID)
	if err != nil {
		return nil, fmt.Errorf("%q is not the ID of a record", in.ID)
	}
	return s.c.GetDecision(ctx, id)
}

func (s *Server) projectConcept(ctx context.Context, in projectConceptIn) (any, error) {
	p, err := s.c.FindAnyProject(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	return s.c.GetProjectConcept(ctx, p.Id)
}
