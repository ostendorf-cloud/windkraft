// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// ListProjects returns the projects, ordered by name. Archived projects only
// when asked for.
func (c *Client) ListProjects(ctx context.Context, archived bool) ([]gen.Project, error) {
	var out []gen.Project
	cursor := ""
	for {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if archived {
			q.Set("archived", "true")
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.ProjectList
		if err := c.do(ctx, http.MethodGet, "/projects", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" {
			return out, nil
		}
		cursor = *page.NextCursor
	}
}

// FindProject returns the project a person names by ID or by name, among the
// projects that are not archived, by the rule of find.
func (c *Client) FindProject(ctx context.Context, ref string) (gen.Project, error) {
	return find(ctx, "project", ref, func(ctx context.Context) ([]gen.Project, error) {
		return c.ListProjects(ctx, false)
	}, projectKey)
}

func projectKey(p gen.Project) (uuid.UUID, string) { return p.Id, p.Name }

// GetProject returns one project by its ID, archived or not.
func (c *Client) GetProject(ctx context.Context, id uuid.UUID) (gen.Project, error) {
	var out gen.Project
	err := c.do(ctx, http.MethodGet, "/projects/"+id.String(), nil, nil, &out)
	return out, err
}

// CreateProject creates a project. A field the caller leaves nil is not sent,
// so the server default applies.
func (c *Client) CreateProject(ctx context.Context, in gen.ProjectCreate) (gen.Project, error) {
	var out gen.Project
	err := c.do(ctx, http.MethodPost, "/projects", nil, in, &out)
	return out, err
}

// UpdateProject changes a project. It is a PATCH: a nil field of in is not
// sent and stays as it is. A non-nil RunnerIds that points at an empty list
// is sent as [], which means every runner.
func (c *Client) UpdateProject(ctx context.Context, id uuid.UUID, in gen.ProjectUpdate) (gen.Project, error) {
	var out gen.Project
	err := c.do(ctx, http.MethodPatch, "/projects/"+id.String(), nil, in, &out)
	return out, err
}

// LiftMergeHold lets the merges of a project go on although its default branch
// is red, and returns the project.
func (c *Client) LiftMergeHold(ctx context.Context, id uuid.UUID) (gen.Project, error) {
	var out gen.Project
	err := c.do(ctx, http.MethodPost, "/projects/"+id.String()+"/lift-merge-hold", nil, nil, &out)
	return out, err
}

// FindAnyProject returns the project a person names by ID or by name, among
// the active and the archived projects. An ID is read directly, a name by the
// rule of find.
func (c *Client) FindAnyProject(ctx context.Context, ref string) (gen.Project, error) {
	if id, err := uuid.Parse(strings.TrimSpace(ref)); err == nil {
		return c.GetProject(ctx, id)
	}
	// The API answers archived=true with the archived projects next to the active ones.
	return find(ctx, "project", ref, func(ctx context.Context) ([]gen.Project, error) {
		return c.ListProjects(ctx, true)
	}, projectKey)
}

// ListWorkflows returns all workflows, following the cursor.
func (c *Client) ListWorkflows(ctx context.Context) ([]gen.Workflow, error) {
	var out []gen.Workflow
	cursor := ""
	for {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.WorkflowList
		if err := c.do(ctx, http.MethodGet, "/workflows", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			return out, nil
		}
		cursor = *page.NextCursor
	}
}
