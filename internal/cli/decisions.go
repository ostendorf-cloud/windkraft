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

// DecisionFilter narrows a list of decision records. The zero value is every
// record.
type DecisionFilter struct {
	Project uuid.UUID
	// Words search the titles and texts.
	Words string
	// Scope is global, project or empty.
	Scope    string
	Statuses []string
}

func (f DecisionFilter) query() url.Values {
	q := url.Values{}
	if f.Project != uuid.Nil {
		q.Set("project_id", f.Project.String())
	}
	if f.Words != "" {
		q.Set("q", f.Words)
	}
	if f.Scope != "" {
		q.Set("scope", f.Scope)
	}
	if len(f.Statuses) > 0 {
		q.Set("status", strings.Join(f.Statuses, ","))
	}
	return q
}

// DecisionPage returns one page of records. With words the server returns the
// best matches and no further page. A limit of 0 is the default of the server.
func (c *Client) DecisionPage(ctx context.Context, f DecisionFilter, limit int, cursor string) (gen.DecisionList, error) {
	q := f.query()
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var out gen.DecisionList
	err := c.do(ctx, http.MethodGet, "/decisions", q, nil, &out)
	return out, err
}

// ListDecisions returns every record of the filter, and with words the best
// matches.
func (c *Client) ListDecisions(ctx context.Context, f DecisionFilter) ([]gen.Decision, error) {
	out := []gen.Decision{}
	err := walkPages(ctx, c, "/decisions", f.query(), allPages, func(page gen.DecisionList) (int, *string) {
		out = append(out, page.Items...)
		return len(page.Items), page.NextCursor
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetDecision returns one record with its text.
func (c *Client) GetDecision(ctx context.Context, id uuid.UUID) (gen.DecisionDetail, error) {
	var out gen.DecisionDetail
	err := c.do(ctx, http.MethodGet, "/decisions/"+id.String(), nil, nil, &out)
	return out, err
}

// GetProjectConcept returns the concept of a project and the state of its
// index.
func (c *Client) GetProjectConcept(ctx context.Context, project uuid.UUID) (gen.ProjectConcept, error) {
	var out gen.ProjectConcept
	err := c.do(ctx, http.MethodGet, "/projects/"+project.String()+"/concept", nil, nil, &out)
	return out, err
}
