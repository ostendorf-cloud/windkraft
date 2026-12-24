-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateProject :one
INSERT INTO projects (name, repository_url, default_branch, workflow_id, default_ask_level, private, push_rule)
VALUES (@name, @repository_url, @default_branch, @workflow_id, @default_ask_level, @private, @push_rule)
RETURNING id, name, repository_url, default_branch, workflow_id, archived, created_at, updated_at, default_ask_level, private, priority_group_id, push_rule;

-- name: GetProject :one
SELECT id, name, repository_url, default_branch, workflow_id, archived, created_at, updated_at, default_ask_level, private, priority_group_id, push_rule
FROM projects
WHERE id = @id;

-- name: GetProjectForUpdate :one
SELECT id, name, repository_url, default_branch, workflow_id, archived, created_at, updated_at, default_ask_level, private, priority_group_id, push_rule
FROM projects
WHERE id = @id
FOR UPDATE;

-- name: ListProjects :many
SELECT id, name, repository_url, default_branch, workflow_id, archived, created_at, updated_at, default_ask_level, private, priority_group_id, push_rule
FROM projects
WHERE (name, id) > (@after_name::text, @after_id::uuid)
  AND (@include_archived::boolean OR NOT archived)
ORDER BY name, id
LIMIT @page_size::int;

-- name: UpdateProject :one
UPDATE projects
SET name = @name, repository_url = @repository_url, default_branch = @default_branch,
    workflow_id = @workflow_id, archived = @archived, private = @private, default_ask_level = @default_ask_level, push_rule = @push_rule, updated_at = now()
WHERE id = @id
RETURNING id, name, repository_url, default_branch, workflow_id, archived, created_at, updated_at, default_ask_level, private, priority_group_id, push_rule;

-- name: SetProjectPriorityGroup :one
UPDATE projects
SET priority_group_id = sqlc.narg('priority_group_id'), updated_at = now()
WHERE id = @id
RETURNING id, name, repository_url, default_branch, workflow_id, archived, created_at, updated_at, default_ask_level, private, priority_group_id, push_rule;

-- name: DeleteProjectRunners :exec
DELETE FROM project_runners WHERE project_id = @project_id;

-- name: InsertProjectRunners :exec
INSERT INTO project_runners (project_id, runner_id)
SELECT @project_id::uuid, unnest(@runner_ids::uuid[]);

-- name: ListProjectRunners :many
SELECT project_id, runner_id
FROM project_runners
WHERE project_id = ANY(@project_ids::uuid[])
ORDER BY project_id, runner_id;

-- name: CountOpenTasksOfProject :one
SELECT count(*)
FROM tasks
WHERE project_id = @project_id AND state NOT IN ('done', 'canceled');

-- name: ListProjectStates :many
SELECT id, archived
FROM projects
WHERE id = ANY(@ids::uuid[])
FOR SHARE;

-- name: GetProjectByRepositoryURL :one
-- The own project wins, then the first by name. The share lock keeps the
-- project from being archived before the task is made.
SELECT * FROM projects
WHERE NOT archived AND lower(repository_url) = lower(@url::text)
ORDER BY (id = @own::uuid) DESC, name, id
LIMIT 1
FOR SHARE;

-- name: ListReadonlyRepositories :many
SELECT DISTINCT ON (repository_url) repository_url, default_branch
FROM projects
WHERE NOT archived AND repository_url <> @own::text
ORDER BY repository_url, name
LIMIT 100;

-- The projects the list of all releases covers.
-- name: ListUnarchivedProjectNames :many
SELECT id, name FROM projects WHERE NOT archived;

-- name: ListProjectsForLookup :many
SELECT id, name, repository_url
FROM projects
WHERE NOT archived
ORDER BY name
LIMIT 50;

-- name: AnyPublicProjectForLookup :one
-- Whether a project the brief of a turn may list is not marked private.
SELECT EXISTS (SELECT 1 FROM projects WHERE NOT archived AND NOT private) AS found;
