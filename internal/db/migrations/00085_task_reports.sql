-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Which other tasks reported a task again. The facts they brought are comments
-- on the reported task. A row with duplicate says that the reporter was closed
-- as a duplicate of the task.
CREATE TABLE task_reports (
    task_id     uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    reporter_id uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    duplicate   boolean     NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, reporter_id),
    CHECK (task_id <> reporter_id)
);

CREATE INDEX task_reports_reporter_id_idx ON task_reports (reporter_id);
-- A task is a duplicate of one task only.
CREATE UNIQUE INDEX task_reports_duplicate_idx ON task_reports (reporter_id) WHERE duplicate;

-- The one definition of which tasks take repeats: every task of a project that
-- is not archived, but a done one only until it is released. In a project
-- without any release a done task takes repeats for 7 days.
CREATE VIEW tasks_taking_reports AS
SELECT t.id AS task_id
FROM tasks t
JOIN projects p ON p.id = t.project_id
WHERE NOT p.archived
  AND (t.state <> 'done'
       OR (t.released_in IS NULL
           AND NOT EXISTS (SELECT 1 FROM project_releases r
                           WHERE r.project_id = t.project_id AND r.published_at >= t.state_changed_at)
           AND (t.state_changed_at > now() - interval '7 days'
                OR EXISTS (SELECT 1 FROM project_releases r WHERE r.project_id = t.project_id))));

-- +goose Down
DROP VIEW tasks_taking_reports;
DROP TABLE task_reports;
