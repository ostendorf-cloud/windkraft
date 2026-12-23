// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// ListPriorityGroups returns the priority groups in their order.
func (c *Client) ListPriorityGroups(ctx context.Context) ([]gen.PriorityGroup, error) {
	var out gen.PriorityGroupList
	err := c.do(ctx, http.MethodGet, "/priority-groups", nil, nil, &out)
	return out.Items, err
}

// FindPriorityGroup returns the group a person names by ID or by name. The name
// is compared as it is first, then without regard to case.
func (c *Client) FindPriorityGroup(ctx context.Context, ref string) (gen.PriorityGroup, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return gen.PriorityGroup{}, errors.New("the priority group is empty")
	}
	groups, err := c.ListPriorityGroups(ctx)
	if err != nil {
		return gen.PriorityGroup{}, err
	}
	if id, err := uuid.Parse(ref); err == nil {
		for _, g := range groups {
			if g.Id == id {
				return g, nil
			}
		}
		return gen.PriorityGroup{}, fmt.Errorf("no priority group with the ID %s", ref)
	}
	for _, same := range []func(string, string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
		var found []gen.PriorityGroup
		for _, g := range groups {
			if same(g.Name, ref) {
				found = append(found, g)
			}
		}
		switch len(found) {
		case 0:
		case 1:
			return found[0], nil
		default:
			return gen.PriorityGroup{}, fmt.Errorf("%d priority groups are named %q: use the ID", len(found), ref)
		}
	}
	return gen.PriorityGroup{}, fmt.Errorf("no priority group named %q", ref)
}

// CreatePriorityGroup adds a group behind the last one.
func (c *Client) CreatePriorityGroup(ctx context.Context, name string) (gen.PriorityGroup, error) {
	var out gen.PriorityGroup
	err := c.do(ctx, http.MethodPost, "/priority-groups", nil, gen.PriorityGroupCreate{Name: name}, &out)
	return out, err
}

// UpdatePriorityGroup renames a group, moves it, or both. A nil field of in
// stays as it is.
func (c *Client) UpdatePriorityGroup(ctx context.Context, id uuid.UUID, in gen.PriorityGroupUpdate) (gen.PriorityGroup, error) {
	var out gen.PriorityGroup
	err := c.do(ctx, http.MethodPatch, "/priority-groups/"+id.String(), nil, in, &out)
	return out, err
}

// DeletePriorityGroup removes the group a person names by ID or by name and
// returns it as it was, with the number of projects it had.
func (c *Client) DeletePriorityGroup(ctx context.Context, ref string) (gen.PriorityGroup, error) {
	g, err := c.FindPriorityGroup(ctx, ref)
	if err != nil {
		return gen.PriorityGroup{}, err
	}
	return g, c.do(ctx, http.MethodDelete, "/priority-groups/"+g.Id.String(), nil, nil, nil)
}

// SetProjectPriorityGroup puts a project into a group. A nil group takes it out.
func (c *Client) SetProjectPriorityGroup(ctx context.Context, project uuid.UUID, group *uuid.UUID) (gen.Project, error) {
	var out gen.Project
	err := c.do(ctx, http.MethodPut, "/projects/"+project.String()+"/priority-group", nil, gen.ProjectPriorityGroup{PriorityGroupId: group}, &out)
	return out, err
}
