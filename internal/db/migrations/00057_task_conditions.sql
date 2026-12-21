-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The stable aim of a task, chosen by the planner of an initiative. A repeated
-- plan with the same key reuses the open task of the project.
ALTER TABLE tasks ADD COLUMN aim_key text CHECK (aim_key ~ '^[a-z0-9][a-z0-9-]{0,79}$');

-- A task whose condition can never hold, or passed its deadline, needs attention.
ALTER TABLE tasks DROP CONSTRAINT tasks_attention_reason_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_attention_reason_check CHECK (attention_reason IN (
    'run_failed', 'visit_limit', 'step_missing', 'stopped', 'runner_lost', 'check_timeout', 'check_error', 'agent_blocked',
    'limit_reached', 'condition_failed'));

-- Two open tasks of one project never share an aim key, also not when two
-- plans run at the same time. A finished task frees its key.
CREATE UNIQUE INDEX tasks_open_aim_key_idx ON tasks (project_id, aim_key)
    WHERE aim_key IS NOT NULL AND state NOT IN ('done', 'canceled');

-- A condition a task waits for before it leaves its queue step. A condition
-- names a concrete expected state. Once satisfied it stays satisfied.
CREATE TABLE task_conditions (
    id                 uuid        PRIMARY KEY DEFAULT uuidv7(),
    task_id            uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    kind               text        NOT NULL CHECK (kind IN ('task_done', 'pull_request_merged', 'release_published',
                                                            'image_published', 'http_version')),
    -- Only for task_done: the task that has to be done.
    depends_on_task_id uuid        REFERENCES tasks (id),
    -- The pull request URL, the repository URL, the image reference or the URL.
    target             text        CHECK (char_length(target) <= 2000),
    -- The tag, the digest or the expected value.
    expect             text        CHECK (char_length(expect) <= 2000),
    json_field         text        CHECK (char_length(json_field) <= 200),
    deadline_at        timestamptz NOT NULL,
    satisfied_at       timestamptz,
    failed_at          timestamptz,
    last_checked_at    timestamptz,
    last_detail        text        CHECK (char_length(last_detail) <= 2000),
    -- The probe that is on its way to a runner.
    probe_runner_id    uuid        REFERENCES runners (id),
    probe_sent_at      timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CHECK ((kind = 'task_done') = (depends_on_task_id IS NOT NULL AND target IS NULL)),
    CHECK (kind = 'task_done' OR target IS NOT NULL),
    CHECK (kind NOT IN ('release_published', 'http_version') OR expect IS NOT NULL),
    CHECK (task_id <> depends_on_task_id),
    CHECK (satisfied_at IS NULL OR failed_at IS NULL)
);

CREATE INDEX task_conditions_task_id_idx ON task_conditions (task_id);
CREATE INDEX task_conditions_depends_on_task_id_idx ON task_conditions (depends_on_task_id);
CREATE INDEX task_conditions_probe_runner_id_idx ON task_conditions (probe_runner_id);
CREATE INDEX task_conditions_open_idx ON task_conditions (deadline_at) WHERE satisfied_at IS NULL AND failed_at IS NULL;

-- A session that writes to the repository. One such run per repository runs at
-- a time.
ALTER TABLE sessions ADD COLUMN writes boolean NOT NULL DEFAULT false;

-- The steps that write in the stored workflows: the steps with the keys of the
-- default workflow. Steps with other keys keep no limit.
UPDATE workflows
SET document = jsonb_set(
        document, '{steps}',
        (SELECT jsonb_agg(
                    CASE WHEN s ->> 'type' = 'agent' AND s ->> 'key' IN ('implement', 'review', 'security', 'open_pr')
                              AND jsonb_typeof(s -> 'agent') = 'object'
                         THEN jsonb_set(s, '{agent,writes}', 'true'::jsonb)
                         ELSE s END
                    ORDER BY ord)
         FROM jsonb_array_elements(document -> 'steps') WITH ORDINALITY AS e (s, ord)),
        false),
    updated_at = now()
WHERE jsonb_typeof(document -> 'steps') = 'array';

-- +goose Down
UPDATE tasks SET attention_reason = 'agent_blocked' WHERE attention_reason = 'condition_failed';
ALTER TABLE tasks DROP CONSTRAINT tasks_attention_reason_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_attention_reason_check CHECK (attention_reason IN (
    'run_failed', 'visit_limit', 'step_missing', 'stopped', 'runner_lost', 'check_timeout', 'check_error', 'agent_blocked', 'limit_reached'));
ALTER TABLE sessions DROP COLUMN writes;
DROP TABLE task_conditions;
DROP INDEX tasks_open_aim_key_idx;
ALTER TABLE tasks DROP COLUMN aim_key;
