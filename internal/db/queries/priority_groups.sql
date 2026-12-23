-- SPDX-License-Identifier: Elastic-2.0

-- The count leaves out archived projects.
-- name: ListPriorityGroups :many
SELECT g.id, g.name, g.position, g.created_at, g.updated_at,
       (SELECT count(*) FROM projects p WHERE p.priority_group_id = g.id AND NOT p.archived)::int AS project_count
FROM priority_groups g
ORDER BY g.position
LIMIT @page_size::int;

-- name: GetPriorityGroup :one
SELECT g.id, g.name, g.position, g.created_at, g.updated_at,
       (SELECT count(*) FROM projects p WHERE p.priority_group_id = g.id AND NOT p.archived)::int AS project_count
FROM priority_groups g
WHERE g.id = @id;

-- name: CountPriorityGroups :one
SELECT count(*)::int FROM priority_groups;

-- name: CreatePriorityGroup :one
INSERT INTO priority_groups (name, position)
VALUES (@name, @position)
RETURNING id;

-- name: RenamePriorityGroup :exec
UPDATE priority_groups SET name = @name, updated_at = now() WHERE id = @id;

-- Moves one group and shifts the ones between its old and its new position.
-- name: MovePriorityGroup :exec
UPDATE priority_groups
SET position = CASE
        WHEN id = @id THEN @to_position::int
        WHEN @to_position::int < @from_position::int THEN position + 1
        ELSE position - 1
    END,
    updated_at = now()
WHERE position BETWEEN LEAST(@from_position::int, @to_position::int) AND GREATEST(@from_position::int, @to_position::int);

-- name: DeletePriorityGroup :one
DELETE FROM priority_groups WHERE id = @id RETURNING position;

-- name: ClosePriorityGroupGap :exec
UPDATE priority_groups SET position = position - 1, updated_at = now() WHERE position > @removed::int;

-- One change of the groups at a time, so the positions stay without a gap.
-- name: LockPriorityGroups :exec
SELECT pg_advisory_xact_lock(hashtext('priority_groups'));

-- name: ListProjectGroupNumbers :many
SELECT project_id, group_number, group_name, has_groups
FROM project_group_numbers
WHERE project_id = ANY (@project_ids::uuid[]);
