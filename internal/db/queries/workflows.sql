-- SPDX-License-Identifier: Elastic-2.0

-- name: CreateWorkflow :one
INSERT INTO workflows (name, builtin, run_settings, origin_revision_id)
VALUES (@name, sqlc.narg('builtin'), @run_settings, sqlc.narg('origin_revision_id'))
RETURNING id;

-- name: InsertWorkflowRevision :one
-- The number follows the newest one. The caller holds the row of the workflow.
INSERT INTO workflow_revisions (workflow_id, number, document, release)
SELECT @workflow_id::uuid,
       COALESCE((SELECT max(r.number) FROM workflow_revisions r WHERE r.workflow_id = @workflow_id::uuid), 0) + 1,
       @document::jsonb, sqlc.narg('release')::text
RETURNING id;

-- name: UpdateWorkflow :exec
-- Without a revision the newest one stays. Every update empties the document of
-- an older release.
UPDATE workflows
SET name = @name, run_settings = @run_settings, revision_id = COALESCE(sqlc.narg('revision_id'), revision_id),
    document = NULL, version = version + 1, updated_at = now()
WHERE id = @id;

-- name: GetWorkflow :one
SELECT w.id, w.name, w.version, w.builtin, w.run_settings, w.created_at, w.updated_at,
       r.id AS revision_id, r.number AS revision, r.document,
       o.workflow_id AS origin_workflow_id, o.number AS origin_revision, ow.name AS origin_name, o.id AS origin_revision_id
FROM workflows w
JOIN workflow_revisions r ON r.id = w.revision_id
LEFT JOIN workflow_revisions o ON o.id = w.origin_revision_id
LEFT JOIN workflows ow ON ow.id = o.workflow_id
WHERE w.id = @id AND w.deleted_at IS NULL;

-- name: ListWorkflows :many
SELECT w.id, w.name, w.version, w.builtin, w.run_settings, w.created_at, w.updated_at,
       r.id AS revision_id, r.number AS revision, r.document,
       o.workflow_id AS origin_workflow_id, o.number AS origin_revision, ow.name AS origin_name, o.id AS origin_revision_id
FROM workflows w
JOIN workflow_revisions r ON r.id = w.revision_id
LEFT JOIN workflow_revisions o ON o.id = w.origin_revision_id
LEFT JOIN workflows ow ON ow.id = o.workflow_id
WHERE w.deleted_at IS NULL AND (w.name, w.id) > (@after_name::text, @after_id::uuid)
ORDER BY w.name, w.id
LIMIT @page_size::int;

-- name: LockWorkflow :one
SELECT id, version, builtin FROM workflows WHERE id = @id AND deleted_at IS NULL FOR UPDATE;

-- name: GetWorkflowForShare :one
SELECT id FROM workflows WHERE id = @id AND deleted_at IS NULL FOR SHARE;

-- name: LockWorkflowOfTask :one
-- The workflow of a task, its own or the one of its project, held so that it
-- cannot be deleted while the task is pinned to it.
SELECT w.revision_id
FROM tasks t
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = COALESCE(t.workflow_id, p.workflow_id)
WHERE t.id = @task_id
FOR SHARE OF w;

-- name: PinTaskRevision :exec
UPDATE tasks SET workflow_revision_id = @revision_id WHERE id = @task_id AND workflow_revision_id IS NULL;

-- name: PinStartedTasks :execrows
-- Every open task that already has a run and no pin takes the newest revision.
UPDATE tasks t
SET workflow_revision_id = w.revision_id
FROM projects p, workflows w
WHERE p.id = t.project_id AND w.id = COALESCE(t.workflow_id, p.workflow_id) AND t.workflow_revision_id IS NULL AND t.state NOT IN ('done', 'canceled')
  AND EXISTS (SELECT 1 FROM sessions s JOIN runs r ON r.session_id = s.id WHERE s.task_id = t.id);

-- name: GetRevision :one
-- One revision with the workflow it belongs to, deleted or not.
SELECT w.id AS workflow_id, w.name, w.builtin, w.run_settings, r.id AS revision_id, r.number AS revision, r.document
FROM workflow_revisions r
JOIN workflows w ON w.id = r.workflow_id
WHERE r.id = @id;

-- name: GetRevisionByNumber :one
SELECT w.id AS workflow_id, w.name, w.builtin, w.run_settings, r.id AS revision_id, r.number AS revision, r.document
FROM workflow_revisions r
JOIN workflows w ON w.id = r.workflow_id
WHERE r.workflow_id = @workflow_id AND r.number = @number;

-- name: GetNewestRevision :one
SELECT w.id AS workflow_id, w.name, w.builtin, w.run_settings, r.id AS revision_id, r.number AS revision, r.document
FROM workflows w
JOIN workflow_revisions r ON r.id = w.revision_id
WHERE w.id = @id;

-- name: ListProjectNamesOfWorkflow :many
-- An archived project counts.
SELECT name FROM projects WHERE workflow_id = @workflow_id ORDER BY name LIMIT 100;

-- name: ListOpenTaskNumbersOfWorkflow :many
-- The open tasks that are pinned to a revision of the workflow, or that name it
-- and have no pin yet.
SELECT t.number
FROM tasks t
LEFT JOIN workflow_revisions r ON r.id = t.workflow_revision_id
WHERE (r.workflow_id = @workflow_id::uuid OR (t.workflow_revision_id IS NULL AND t.workflow_id = @workflow_id::uuid))
  AND t.state NOT IN ('done', 'canceled')
ORDER BY t.number
LIMIT 100;

-- name: DeleteWorkflow :exec
-- The row and its revisions stay for the tasks that name them.
UPDATE workflows SET deleted_at = now(), updated_at = now() WHERE id = @id;

-- name: ExistingWorkflowIDs :many
SELECT id
FROM workflows
WHERE id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- name: SetWorkflowBuiltin :exec
UPDATE workflows SET builtin = @builtin WHERE id = @id;

-- name: ListWorkflowNames :many
SELECT name FROM workflows WHERE deleted_at IS NULL;

-- Serializes the upgrade of the workflows when several servers start at once.
-- name: LockDefaults :exec
SELECT pg_advisory_xact_lock(7001);

-- name: ListWorkflowsForUpdate :many
-- document is set only on a row of an older release.
SELECT w.id, w.name, w.builtin, w.document, w.run_settings, w.created_at, w.deleted_at, r.document AS revision_document
FROM workflows w
LEFT JOIN workflow_revisions r ON r.id = w.revision_id
ORDER BY w.id
FOR UPDATE OF w;

-- The first revision of a new workflow: no version counts up.
-- name: SetWorkflowRevision :exec
UPDATE workflows SET revision_id = @revision_id WHERE id = @id;

-- name: GetTaskWorkflow :one
-- What a task walks: the revision it is pinned to, or else the newest one of its
-- own workflow or of the workflow of its project. description_locked: an
-- unfinished task stands on a step that only a person approves.
SELECT r.workflow_id, r.number,
       (t.state NOT IN ('done', 'canceled') AND EXISTS (
           SELECT 1 FROM jsonb_array_elements(r.document -> 'steps') s
           WHERE s ->> 'key' = t.step_key AND s -> 'human' ->> 'person_only' = 'true'))::boolean AS description_locked
FROM tasks t
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = COALESCE(t.workflow_id, p.workflow_id)
JOIN workflow_revisions r ON r.id = COALESCE(t.workflow_revision_id, w.revision_id)
WHERE t.id = @task_id;

-- name: LockRunSettingsNamingAccount :many
-- Every workflow that names the account, deleted ones and steps of older
-- revisions included: a task may still be pinned to them.
SELECT id, run_settings
FROM workflows
WHERE jsonb_path_exists(run_settings, '$.*.run ? (@.account == $account)', jsonb_build_object('account', @account::text))
   OR jsonb_path_exists(run_settings, '$.*.fallbacks[*] ? (@.account == $account)', jsonb_build_object('account', @account::text))
ORDER BY id
FOR UPDATE;

-- name: SetRunSettings :exec
-- The version counts up, so that an editor opened before gets a conflict.
UPDATE workflows w
SET run_settings = s.run_settings::jsonb, version = w.version + 1, updated_at = now()
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@run_settings::text[]) AS run_settings) s
WHERE w.id = s.id;

-- name: TokenOverrideSettings :many
SELECT run_settings FROM workflows WHERE run_settings <> '{}'::jsonb;
