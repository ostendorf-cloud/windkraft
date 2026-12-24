-- SPDX-License-Identifier: Elastic-2.0

-- The row of the repository stays locked until the end of the transaction, so
-- two reports of one repository follow each other.
-- name: UpsertRepositoryIndex :exec
INSERT INTO repository_indexes (repository_key, repository_url, commit_sha, concept, skipped)
VALUES (@repository_key, @repository_url, @commit_sha, sqlc.narg('concept'), @skipped)
ON CONFLICT (repository_key) DO UPDATE
SET repository_url = EXCLUDED.repository_url, commit_sha = EXCLUDED.commit_sha, concept = EXCLUDED.concept,
    skipped = EXCLUDED.skipped, indexed_at = now(), updated_at = now();

-- A record keeps its ID while its file keeps its path. An empty date,
-- superseded_by or retired_to is stored as null.
-- name: UpsertDecisionRecords :exec
INSERT INTO decision_records (repository_key, path, number, title, status, decided_on, superseded_by, retired_to, summary, body)
SELECT @repository_key::text, unnest(@paths::text[]), unnest(@numbers::int[]), unnest(@titles::text[]), unnest(@statuses::text[]),
       NULLIF(unnest(@dates::text[]), '')::date, NULLIF(unnest(@superseded_by::text[]), ''), NULLIF(unnest(@retired_to::text[]), ''),
       unnest(@summaries::text[]), unnest(@bodies::text[])
ON CONFLICT (repository_key, path) DO UPDATE
SET number = EXCLUDED.number, title = EXCLUDED.title, status = EXCLUDED.status, decided_on = EXCLUDED.decided_on,
    superseded_by = EXCLUDED.superseded_by, retired_to = EXCLUDED.retired_to, summary = EXCLUDED.summary,
    body = EXCLUDED.body, updated_at = now();

-- name: DeleteOtherDecisionRecords :exec
DELETE FROM decision_records WHERE repository_key = @repository_key AND NOT (path = ANY(@paths::text[]));

-- name: GetRepositoryIndex :one
SELECT repository_key, repository_url, commit_sha, concept, skipped, indexed_at
FROM repository_indexes
WHERE repository_key = @repository_key;

-- name: ListRepositoryIndexStates :many
SELECT repository_key, commit_sha, indexed_at, (concept IS NOT NULL)::boolean AS has_concept
FROM repository_indexes
WHERE repository_key = ANY(@repository_keys::text[])
ORDER BY repository_key
LIMIT 1000;

-- The records of the repositories, the global one first. The key sorts by rank,
-- repository and path, and the cursor of a page is the key of its last record.
-- A repository key and a path hold no space, which sorts before every other
-- character.
-- name: ListDecisionRecords :many
SELECT l.id, l.repository_key, l.path, l.number, l.title, l.status, l.decided_on, l.superseded_by, l.retired_to, l.summary,
       l.repository_url, l.commit_sha, l.sort_key::text AS sort_key
FROM (
    SELECT r.id, r.repository_key, r.path, r.number, r.title, r.status, r.decided_on, r.superseded_by, r.retired_to, r.summary,
           i.repository_url, i.commit_sha,
           ((CASE WHEN r.repository_key = @global_key::text THEN '0' ELSE '1' END) || ' ' || r.repository_key || ' ' || r.path) COLLATE "C" AS sort_key
    FROM decision_records r
    JOIN repository_indexes i ON i.repository_key = r.repository_key
    WHERE r.repository_key = ANY(@repository_keys::text[])
      AND (cardinality(@statuses::text[]) = 0 OR r.status = ANY(@statuses::text[]))
) l
WHERE l.sort_key > @after::text
ORDER BY l.sort_key
LIMIT @page_size::int;

-- name: SearchDecisionRecords :many
SELECT r.id, r.repository_key, r.path, r.number, r.title, r.status, r.decided_on, r.superseded_by, r.retired_to, r.summary,
       i.repository_url, i.commit_sha
FROM decision_records r
JOIN repository_indexes i ON i.repository_key = r.repository_key
WHERE r.repository_key = ANY(@repository_keys::text[])
  AND (cardinality(@statuses::text[]) = 0 OR r.status = ANY(@statuses::text[]))
  AND r.search @@ websearch_to_tsquery('simple', @words::text)
ORDER BY ts_rank(r.search, websearch_to_tsquery('simple', @words::text)) DESC,
         (r.repository_key <> @global_key::text)::int, r.repository_key COLLATE "C", r.path COLLATE "C"
LIMIT @page_size::int;

-- name: GetDecisionRecord :one
SELECT r.id, r.repository_key, r.path, r.number, r.title, r.status, r.decided_on, r.superseded_by, r.retired_to, r.summary,
       r.body, i.repository_url, i.commit_sha
FROM decision_records r
JOIN repository_indexes i ON i.repository_key = r.repository_key
WHERE r.id = @id;

-- The records that bind: the accepted ones of the repositories, the global one
-- first, then by number. A repository has at most 300.
-- name: ListAcceptedDecisionRecords :many
SELECT id, repository_key, number, title
FROM decision_records
WHERE repository_key = ANY(@repository_keys::text[]) AND status = 'accepted'
ORDER BY (repository_key <> @global_key::text)::int, number, repository_key COLLATE "C", path COLLATE "C"
LIMIT @page_size::int;

-- The project of the global records, when one is set and not archived.
-- name: GetDecisionsProject :one
SELECT p.id, p.name, p.repository_url, p.default_branch
FROM settings s
JOIN projects p ON p.id = s.decisions_project_id
WHERE s.singleton AND NOT p.archived;

-- name: ListDecisionProjects :many
SELECT id, name, repository_url
FROM projects
WHERE NOT archived
ORDER BY name, id
LIMIT 1000;

-- The project of the task of a run. A run without a task has none.
-- name: GetTaskRepositoryOfRun :one
SELECT p.id, p.repository_url
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN tasks t ON t.id = s.task_id
JOIN projects p ON p.id = t.project_id
WHERE r.id = @run_id;

-- The projects events belong to: the project of an event, else the one of its task.
-- name: ListProjectsOfEvents :many
SELECT name, repository_url
FROM projects
WHERE id = ANY(@project_ids::uuid[])
   OR id IN (SELECT project_id FROM tasks WHERE tasks.id = ANY(@task_ids::uuid[]))
ORDER BY name, id
LIMIT 100;
