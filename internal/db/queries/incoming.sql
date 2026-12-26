-- SPDX-License-Identifier: Elastic-2.0

-- name: InsertSource :one
INSERT INTO sources (kind, name, external_key, project_id, start_labels, start_authors, enabled, owner_user_id)
VALUES (@kind, @name, @external_key, @project_id, @start_labels, @start_authors, @enabled, @owner_user_id)
RETURNING id, kind, name, external_key, project_id, start_labels, start_authors, enabled, reconciled_at, created_at, updated_at, owner_user_id;

-- The handlers name the owner in every read: a foreign row is like none. The
-- background code has no person and loads by the ID alone, with the queries
-- named Load.

-- name: GetSource :one
SELECT id, kind, name, external_key, project_id, start_labels, start_authors, enabled, reconciled_at, created_at, updated_at, owner_user_id
FROM sources
WHERE id = @id AND owner_user_id = @owner_user_id;

-- name: LoadSource :one
SELECT id, kind, name, external_key, project_id, start_labels, start_authors, enabled, reconciled_at, created_at, updated_at, owner_user_id
FROM sources
WHERE id = @id;

-- name: GetSourceForUpdate :one
SELECT id, kind, name, external_key, project_id, start_labels, start_authors, enabled, reconciled_at, created_at, updated_at, owner_user_id
FROM sources
WHERE id = @id AND owner_user_id = @owner_user_id
FOR UPDATE;

-- name: FindSource :one
SELECT id, kind, name, external_key, project_id, start_labels, start_authors, enabled, reconciled_at, created_at, updated_at, owner_user_id
FROM sources
WHERE owner_user_id = @owner_user_id AND kind = @kind AND external_key = @external_key
-- A change of the repository waits until the item of a delivery is stored.
FOR KEY SHARE;

-- name: ListSources :many
SELECT id, kind, name, external_key, project_id, start_labels, start_authors, enabled, reconciled_at, created_at, updated_at, owner_user_id
FROM sources
WHERE owner_user_id = @owner_user_id AND (name, id) > (@after_name::text, @after_id::uuid)
ORDER BY name, id
LIMIT @page_size::int;

-- name: ListEnabledSourcesOfKind :many
SELECT id, kind, name, external_key, project_id, start_labels, start_authors, enabled, reconciled_at, created_at, updated_at, owner_user_id
FROM sources
WHERE kind = @kind AND enabled
ORDER BY id;

-- name: UpdateSource :one
UPDATE sources
SET name = @name, external_key = @external_key, project_id = @project_id, start_labels = @start_labels,
    start_authors = @start_authors, enabled = @enabled, updated_at = now()
WHERE id = @id
RETURNING id, kind, name, external_key, project_id, start_labels, start_authors, enabled, reconciled_at, created_at, updated_at, owner_user_id;

-- name: SetSourceReconciled :exec
UPDATE sources SET reconciled_at = @reconciled_at WHERE id = @id;

-- name: SwitchSourceOff :execrows
-- Only while the source is on and still has the place that was checked.
UPDATE sources SET enabled = false, updated_at = now()
WHERE id = @id AND enabled AND external_key = @external_key;

-- name: GetSourceReader :one
SELECT github_id, github_login FROM users WHERE id = @id;

-- name: ListOwnersOfIssue :many
-- The people a delivery of an issue concerns: those with a source for its place
-- and those who have its item already.
SELECT owner_user_id FROM sources WHERE sources.kind = @kind AND external_key = ANY(@keys::text[])
UNION
SELECT owner_user_id FROM incoming_items WHERE incoming_items.kind = @kind AND external_id = @external_id
ORDER BY owner_user_id;

-- name: DeleteSource :exec
DELETE FROM sources WHERE id = @id;

-- name: CountItemsOfSource :one
SELECT count(*) FROM incoming_items WHERE source_id = @source_id;

-- name: FindProjectByRepository :one
SELECT id
FROM projects
WHERE NOT archived
  AND lower(regexp_replace(regexp_replace(repository_url, '^(git@github\.com:|https://github\.com/)', ''), '\.git$', '')) = lower(@repository::text)
ORDER BY created_at, id
LIMIT 1;

-- name: UpsertIncomingItem :one
INSERT INTO incoming_items (source_id, kind, external_id, number_label, url, title, body, author, labels, owner_user_id)
VALUES (@source_id, @kind, @external_id, @number_label, @url, @title, @body, @author, @labels, @owner_user_id)
ON CONFLICT (owner_user_id, kind, external_id) DO UPDATE
SET number_label = EXCLUDED.number_label, url = EXCLUDED.url, title = EXCLUDED.title, body = EXCLUDED.body,
    labels = EXCLUDED.labels, author = COALESCE(NULLIF(EXCLUDED.author, ''), incoming_items.author), updated_at = now()
RETURNING id, source_id, kind, external_id, number_label, url, title, body, author, labels, state, task_id,
          decided_by_user_id, status_comment_id, reported_status, created_at, updated_at, owner_user_id;

-- name: FindIncomingItemForUpdate :one
SELECT id, source_id, kind, external_id, number_label, url, title, body, author, labels, state, task_id,
       decided_by_user_id, status_comment_id, reported_status, created_at, updated_at, owner_user_id
FROM incoming_items
WHERE owner_user_id = @owner_user_id AND kind = @kind AND external_id = @external_id
FOR UPDATE;

-- name: LoadIncomingItem :one
SELECT id, source_id, kind, external_id, number_label, url, title, body, author, labels, state, task_id,
       decided_by_user_id, status_comment_id, reported_status, created_at, updated_at, owner_user_id
FROM incoming_items
WHERE id = @id;

-- name: GetIncomingItemForUpdate :one
SELECT id, source_id, kind, external_id, number_label, url, title, body, author, labels, state, task_id,
       decided_by_user_id, status_comment_id, reported_status, created_at, updated_at, owner_user_id
FROM incoming_items
WHERE id = @id AND owner_user_id = @owner_user_id
FOR UPDATE;

-- name: ListIncomingItems :many
SELECT id, source_id, kind, external_id, number_label, url, title, body, author, labels, state, task_id,
       decided_by_user_id, status_comment_id, reported_status, created_at, updated_at, owner_user_id
FROM incoming_items
WHERE owner_user_id = @owner_user_id
  AND (sqlc.narg('state')::text IS NULL OR state = sqlc.narg('state'))
  AND (NOT @has_cursor::boolean OR id < @after_id::uuid)
ORDER BY id DESC
LIMIT @page_size::int;

-- name: CountWaitingIncomingItems :one
SELECT count(*) FROM incoming_items WHERE owner_user_id = @owner_user_id AND state = 'waiting';

-- name: SetIncomingItemStarted :one
UPDATE incoming_items
SET state = 'started', task_id = @task_id, decided_by_user_id = @decided_by_user_id, updated_at = now()
WHERE id = @id
RETURNING id, source_id, kind, external_id, number_label, url, title, body, author, labels, state, task_id,
          decided_by_user_id, status_comment_id, reported_status, created_at, updated_at, owner_user_id;

-- name: SetIncomingItemIgnored :one
UPDATE incoming_items
SET state = 'ignored', decided_by_user_id = @decided_by_user_id, updated_at = now()
WHERE id = @id
RETURNING id, source_id, kind, external_id, number_label, url, title, body, author, labels, state, task_id,
          decided_by_user_id, status_comment_id, reported_status, created_at, updated_at, owner_user_id;

-- name: SetIncomingItemReported :exec
UPDATE incoming_items
SET status_comment_id = @status_comment_id, reported_status = @reported_status, updated_at = now()
WHERE id = @id;

-- name: GetIncomingItemOfTask :one
SELECT id, source_id, kind, external_id, number_label, url, title, body, author, labels, state, task_id,
       decided_by_user_id, status_comment_id, reported_status, created_at, updated_at, owner_user_id
FROM incoming_items
WHERE task_id = @task_id;

-- name: ListUnreportedItemsOfSource :many
SELECT i.id, i.source_id, i.kind, i.external_id, i.number_label, i.url, i.title, i.body, i.author, i.labels, i.state, i.task_id,
       i.decided_by_user_id, i.status_comment_id, i.reported_status, i.created_at, i.updated_at, i.owner_user_id
FROM incoming_items i
WHERE i.source_id = @source_id AND i.state = 'started'
  AND (i.reported_status IS NULL OR i.reported_status NOT IN ('done', 'canceled'))
ORDER BY i.id
LIMIT 500;
