-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The last look at the head of the default branch of a project and the hold of
-- its merges. There are rows only while the server has a GitHub App.
CREATE TABLE default_branch_checks (
    project_id        uuid        PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    state             text        NOT NULL DEFAULT 'unknown' CHECK (state IN ('red', 'pending', 'green', 'unknown', 'no_access')),
    head_sha          text        NOT NULL DEFAULT '',
    -- The red checks as [{"name": ..., "url": ...}]. They stay while a hold lasts.
    red_checks        jsonb       NOT NULL DEFAULT '[]',
    error             text        NOT NULL DEFAULT '',
    checked_at        timestamptz NOT NULL DEFAULT now(),
    held_since        timestamptz,
    lifted_at         timestamptz,
    lifted_by_user_id uuid        REFERENCES users (id) ON DELETE SET NULL,
    lifted_checks     text[]      NOT NULL DEFAULT '{}',
    repair_task_id    uuid        REFERENCES tasks (id) ON DELETE SET NULL,
    -- The head commit the repair task was filed or taken for.
    repair_head_sha   text        NOT NULL DEFAULT '',
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX default_branch_checks_lifted_by_user_id_idx ON default_branch_checks (lifted_by_user_id);
CREATE INDEX default_branch_checks_repair_task_id_idx ON default_branch_checks (repair_task_id);

-- The repair tasks and the repository and branch each was filed for. It is kept
-- apart from the checks of a project, whose row is deleted when the project
-- names another branch, so an open repair task is always found again.
CREATE TABLE repair_tasks (
    task_id    uuid        PRIMARY KEY REFERENCES tasks (id) ON DELETE CASCADE,
    -- "owner/name@branch", owner and name in lower case.
    branch_key text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX repair_tasks_branch_key_idx ON repair_tasks (branch_key);

-- The one definition of which tasks have their merge held: the project has a
-- hold that is not lifted, and the task is not its repair task.
CREATE VIEW merge_held_tasks AS
SELECT t.id AS task_id, d.held_since
FROM tasks t
JOIN default_branch_checks d ON d.project_id = t.project_id
WHERE d.held_since IS NOT NULL
  AND d.lifted_at IS NULL
  AND d.repair_task_id IS DISTINCT FROM t.id;

-- The server creates tasks too.
ALTER TABLE tasks DROP CONSTRAINT tasks_created_by_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_created_by_check CHECK (created_by IN ('user', 'agent', 'source', 'orchestrator', 'system')) NOT VALID;
ALTER TABLE tasks VALIDATE CONSTRAINT tasks_created_by_check;

ALTER TABLE notifications DROP CONSTRAINT notifications_reason_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_reason_check
        CHECK (reason IN ('human_step', 'needs_attention', 'login', 'host_key', 'network', 'disk', 'preflight', 'secret_caught', 'default_branch_red')) NOT VALID;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_reason_check;

-- +goose Down
DELETE FROM notifications WHERE reason = 'default_branch_red';

ALTER TABLE notifications
    DROP CONSTRAINT notifications_reason_check,
    ADD CONSTRAINT notifications_reason_check
        CHECK (reason IN ('human_step', 'needs_attention', 'login', 'host_key', 'network', 'disk', 'preflight', 'secret_caught'));

DROP VIEW merge_held_tasks;
DROP TABLE default_branch_checks;
DROP TABLE repair_tasks;

DELETE FROM tasks WHERE created_by = 'system';

ALTER TABLE tasks
    DROP CONSTRAINT tasks_created_by_check,
    ADD CONSTRAINT tasks_created_by_check CHECK (created_by IN ('user', 'agent', 'source', 'orchestrator'));
