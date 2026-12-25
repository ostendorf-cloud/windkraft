// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// referenceFields are the fields of a request or of the values before that hold
// the ID of a task, project, runner, workflow or priority group.
var referenceFields = map[string]bool{
	"id": true, "project_id": true, "runner_id": true, "workflow_id": true, "priority_group_id": true,
	"blocked_by": true, "task_ids": true, "until_task_id": true,
}

// references adds the IDs a document mentions under one of those fields.
func references(v any, referring bool, into map[uuid.UUID]bool) {
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			references(value, referenceFields[key], into)
		}
	case []any:
		for _, value := range v {
			references(value, referring, into)
		}
	case string:
		if id, err := uuid.Parse(v); err == nil && referring {
			into[id] = true
		}
	}
}

// namesOf names what an entry mentions, so a person reads no bare ID.
func namesOf(ctx context.Context, q *sqlcgen.Queries, e gen.OrchestratorLogEntry) (map[string]string, error) {
	found := map[uuid.UUID]bool{}
	references(e.Request, false, found)
	if e.Before != nil {
		references(*e.Before, false, found)
	}
	for _, id := range []*uuid.UUID{e.WorkflowId, e.ProjectId, e.RunnerId} {
		if id != nil {
			found[*id] = true
		}
	}
	out := map[string]string{}
	if len(found) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, 0, len(found))
	for id := range found {
		ids = append(ids, id)
	}
	rows, err := q.OrchestratorNames(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("name what the entry mentions: %w", err)
	}
	for _, r := range rows {
		out[r.ID.String()] = r.Name
	}
	return out, nil
}
