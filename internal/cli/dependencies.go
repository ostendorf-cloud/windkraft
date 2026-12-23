// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// StartTaskAnyway waives the open dependencies of a task.
func (c *Client) StartTaskAnyway(ctx context.Context, id uuid.UUID) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/start-anyway", nil, nil, &out)
	return out, err
}

// ReopenTask starts a canceled task again.
func (c *Client) ReopenTask(ctx context.Context, id uuid.UUID) (gen.Task, error) {
	var out gen.Task
	err := c.do(ctx, http.MethodPost, "/tasks/"+id.String()+"/reopen", nil, nil, &out)
	return out, err
}

// TaskIDs looks up the tasks a person names by ID or number.
func (c *Client) TaskIDs(ctx context.Context, refs []string) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, len(refs))
	for _, ref := range refs {
		t, err := c.FindTask(ctx, ref)
		if err != nil {
			return nil, err
		}
		ids = append(ids, t.Id)
	}
	return ids, nil
}

// ChangedDependencies returns the list of dependencies of a task with the IDs
// of add and without the tasks that remove names by ID or number.
func ChangedDependencies(current []gen.TaskDependency, add []uuid.UUID, remove []string) []uuid.UUID {
	removed := func(d gen.TaskDependency) bool {
		return slices.ContainsFunc(remove, func(ref string) bool {
			ref = strings.TrimPrefix(strings.TrimSpace(ref), "#")
			return ref == strconv.Itoa(d.Number) || strings.EqualFold(ref, d.Id.String())
		})
	}
	out := []uuid.UUID{}
	for _, d := range current {
		if !removed(d) {
			out = append(out, d.Id)
		}
	}
	for _, id := range add {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// NotLinked returns the first of the refs that names no task of the list, or
// an empty text.
func NotLinked(current []gen.TaskDependency, refs []string) string {
	for _, ref := range refs {
		if len(ChangedDependencies(current, nil, []string{ref})) == len(current) {
			return ref
		}
	}
	return ""
}

// WaitsFor names the tasks a task still waits for, such as "#12, #15". It is
// empty for a finished task and without an open dependency.
func WaitsFor(state gen.TaskState, deps []gen.TaskDependency) string {
	if state == gen.TaskStateDone || state == gen.TaskStateCanceled {
		return ""
	}
	var out []string
	for _, d := range deps {
		if !d.Waived && d.State != gen.TaskStateDone {
			out = append(out, "#"+strconv.Itoa(d.Number))
		}
	}
	return strings.Join(out, ", ")
}
