-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A revision holds the rules and steps of one saved text of a workflow and is
-- never updated. What runs a step and its time limit are run_settings of the
-- workflow, by step key.
CREATE TABLE workflow_revisions (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    workflow_id uuid        NOT NULL REFERENCES workflows (id) ON DELETE CASCADE,
    number      integer     NOT NULL CHECK (number >= 1),
    document    jsonb       NOT NULL CHECK (
        jsonb_typeof(document) = 'object'
        AND jsonb_typeof(document -> 'shape') = 'number'
        AND jsonb_typeof(document -> 'steps') = 'array'
        AND jsonb_array_length(document -> 'steps') >= 1
    ),
    -- The release that brought the text, for a built-in workflow only.
    release     text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workflow_id, number)
);

-- document stays for one release: the server converts the documents it still
-- finds at its start and then empties the column.
ALTER TABLE workflows
    ALTER COLUMN document DROP NOT NULL,
    ADD COLUMN revision_id        uuid REFERENCES workflow_revisions (id),
    ADD COLUMN run_settings       jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(run_settings) = 'object'),
    ADD COLUMN origin_revision_id uuid REFERENCES workflow_revisions (id),
    ADD COLUMN deleted_at         timestamptz;
CREATE INDEX workflows_revision_id_idx ON workflows (revision_id);
CREATE INDEX workflows_origin_revision_id_idx ON workflows (origin_revision_id);

ALTER TABLE tasks ADD COLUMN workflow_revision_id uuid REFERENCES workflow_revisions (id);
CREATE INDEX tasks_workflow_revision_id_idx ON tasks (workflow_revision_id);

-- Held tasks read the queue step from the revision of the task, not from the emptied document.
CREATE OR REPLACE VIEW held_tasks AS
SELECT t.id AS task_id
FROM tasks t
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = p.workflow_id
JOIN workflow_revisions r ON r.id = COALESCE(t.workflow_revision_id, w.revision_id)
WHERE t.state = 'active' AND t.step_status = 'waiting'
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(r.document -> 'steps') s
              WHERE s ->> 'key' = t.step_key AND s ->> 'type' = 'queue')
  AND EXISTS (SELECT 1 FROM task_dependencies d
              JOIN tasks b ON b.id = d.blocked_by_id
              WHERE d.task_id = t.id AND d.waived_at IS NULL AND b.state <> 'done');

-- The text a version named was overwritten, so older runs name no revision.
ALTER TABLE runs DROP COLUMN workflow_version, ADD COLUMN workflow_revision integer;

-- +goose Down
ALTER TABLE runs DROP COLUMN workflow_revision, ADD COLUMN workflow_version integer;

-- The newest revision goes back into the document, with the run settings on its
-- agent steps. A built-in workflow also gets the time limits of its release.
UPDATE workflows w
SET document = jsonb_set(r.document, '{steps}', (
        SELECT jsonb_agg(
            CASE WHEN jsonb_typeof(s.step -> 'agent') = 'object' AND w.run_settings ? (s.step ->> 'key')
                 THEN jsonb_set(s.step, '{agent}', (s.step -> 'agent') || (w.run_settings -> (s.step ->> 'key')))
                 ELSE s.step END
            ORDER BY s.ord)
        FROM jsonb_array_elements(r.document -> 'steps') WITH ORDINALITY AS s(step, ord)))
    || CASE WHEN w.builtin IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('release_timeouts', (
        SELECT COALESCE(jsonb_object_agg(s.step ->> 'key', s.step -> 'agent' -> 'timeout_seconds'), '{}'::jsonb)
        FROM jsonb_array_elements(r.document -> 'steps') AS s(step)
        WHERE s.step -> 'agent' -> 'timeout_seconds' IS NOT NULL)) END
FROM workflow_revisions r
WHERE r.id = w.revision_id;

-- The view reads the document again, before the columns it uses now go away.
CREATE OR REPLACE VIEW held_tasks AS
SELECT t.id AS task_id
FROM tasks t
JOIN projects p ON p.id = t.project_id
JOIN workflows w ON w.id = p.workflow_id
WHERE t.state = 'active' AND t.step_status = 'waiting'
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(w.document -> 'steps') s
              WHERE s ->> 'key' = t.step_key AND s ->> 'type' = 'queue')
  AND EXISTS (SELECT 1 FROM task_dependencies d
              JOIN tasks b ON b.id = d.blocked_by_id
              WHERE d.task_id = t.id AND d.waived_at IS NULL AND b.state <> 'done');

DROP INDEX tasks_workflow_revision_id_idx;
ALTER TABLE tasks DROP COLUMN workflow_revision_id;
ALTER TABLE workflows
    DROP COLUMN revision_id,
    DROP COLUMN run_settings,
    DROP COLUMN origin_revision_id,
    DROP COLUMN deleted_at,
    ALTER COLUMN document SET NOT NULL;
DROP TABLE workflow_revisions;
