// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/decisions"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// records reads the decision records that apply to a turn: the global ones and
// those of the projects its events belong to. A message names no project.
func (g *Gate) records(ctx context.Context, q *sqlcgen.Queries, rows []event, in *brief.OrchestratorInput) error {
	projectIDs, taskIDs := []uuid.UUID{}, []uuid.UUID{}
	for _, e := range rows {
		switch {
		case e.ProjectID != nil:
			projectIDs = append(projectIDs, *e.ProjectID)
		case e.TaskID != nil:
			taskIDs = append(taskIDs, *e.TaskID)
		}
	}
	projects, err := q.ListProjectsOfEvents(ctx, sqlcgen.ListProjectsOfEventsParams{ProjectIds: projectIDs, TaskIds: taskIDs})
	if err != nil {
		return fmt.Errorf("list the projects of the events: %w", err)
	}
	names := map[string]string{}
	var urls []string
	for _, p := range projects {
		repo, err := wire.ParseRepository(p.RepositoryUrl)
		if err != nil {
			continue
		}
		if _, ok := names[repo.Key()]; !ok {
			names[repo.Key()] = p.Name
			urls = append(urls, p.RepositoryUrl)
		}
	}
	found, err := decisions.Accepted(ctx, q, urls)
	if err != nil {
		return err
	}
	for _, r := range found {
		scope := names[r.RepositoryKey]
		if r.Global {
			scope = "all projects"
		}
		in.Records = append(in.Records, brief.TurnDecision{
			ID: fmt.Sprintf("%04d", r.Number), Scope: scope, Short: r.Title, Link: "GET /v1/decisions/" + r.ID.String(),
		})
	}
	return nil
}
