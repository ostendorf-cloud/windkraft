// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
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

// FindProject returns the project a person names by ID or by name. The name
// is compared as it is first, then without regard to case. It is an error when
// the name fits more than one project.
func (c *Client) FindProject(ctx context.Context, ref string) (gen.Project, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return gen.Project{}, errors.New("the project is empty")
	}
	projects, err := c.ListProjects(ctx, false)
	if err != nil {
		return gen.Project{}, err
	}
	if id, err := uuid.Parse(ref); err == nil {
		for _, p := range projects {
			if p.Id == id {
				return p, nil
			}
		}
		return gen.Project{}, fmt.Errorf("no project with the ID %s", ref)
	}
	for _, same := range []func(string, string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
		var found []gen.Project
		for _, p := range projects {
			if same(p.Name, ref) {
				found = append(found, p)
			}
		}
		switch len(found) {
		case 0:
		case 1:
			return found[0], nil
		default:
			return gen.Project{}, fmt.Errorf("%d projects are named %q: use the ID", len(found), ref)
		}
	}
	return gen.Project{}, fmt.Errorf("no project named %q", ref)
}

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
// the active and the archived projects (one list: the API adds the archived
// projects to the active ones when asked). The name is compared as it is first,
// then without regard to case. It is an error when the name fits more than
// one project.
func (c *Client) FindAnyProject(ctx context.Context, ref string) (gen.Project, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return gen.Project{}, errors.New("the project is empty")
	}
	if id, err := uuid.Parse(ref); err == nil {
		return c.GetProject(ctx, id)
	}
	// The API answers archived=true with the archived projects next to the active ones.
	projects, err := c.ListProjects(ctx, true)
	if err != nil {
		return gen.Project{}, err
	}
	return projectByName(projects, ref)
}

// projectByName picks the one project a name fits.
func projectByName(projects []gen.Project, ref string) (gen.Project, error) {
	for _, same := range []func(string, string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
		var found []gen.Project
		for _, p := range projects {
			if same(p.Name, ref) {
				found = append(found, p)
			}
		}
		switch len(found) {
		case 0:
		case 1:
			return found[0], nil
		default:
			return gen.Project{}, fmt.Errorf("%d projects are named %q: use the ID", len(found), ref)
		}
	}
	return gen.Project{}, fmt.Errorf("no project named %q", ref)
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

// FindWorkflow returns the ID of the workflow a person names by ID or by
// exact name. An ID passes through without a lookup. A name must match
// exactly one workflow.
func (c *Client) FindWorkflow(ctx context.Context, ref string) (uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		return id, nil
	}
	workflows, err := c.ListWorkflows(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	var found []uuid.UUID
	for _, w := range workflows {
		if w.Name == ref {
			found = append(found, w.Id)
		}
	}
	switch len(found) {
	case 0:
		return uuid.Nil, fmt.Errorf("no workflow with the name %q", ref)
	case 1:
		return found[0], nil
	default:
		return uuid.Nil, fmt.Errorf("%d workflows have the name %q: use the ID", len(found), ref)
	}
}
