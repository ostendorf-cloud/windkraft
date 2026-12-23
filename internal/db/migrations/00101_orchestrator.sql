-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The one orchestrator of the installation (decisions/0009). Without the row the
-- mode is off.
CREATE TABLE orchestrator (
    id                  uuid        PRIMARY KEY DEFAULT uuidv7(),
    singleton           boolean     NOT NULL UNIQUE DEFAULT true CHECK (singleton),
    mode                text        NOT NULL DEFAULT 'off' CHECK (mode IN ('off', 'built-in', 'external')),
    -- The SHA-256 hash of the token of an external session.
    token_hash          bytea       CHECK (octet_length(token_hash) = 32),
    token_created_at    timestamptz,
    token_created_by    uuid        REFERENCES users (id),
    token_last_used_at  timestamptz,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CHECK ((token_hash IS NULL) = (token_created_at IS NULL)),
    CHECK ((token_hash IS NULL) = (token_created_by IS NULL))
);

CREATE INDEX orchestrator_token_created_by_idx ON orchestrator (token_created_by);

-- What a person changed of the authority. A key without a row has its default.
CREATE TABLE orchestrator_authority (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    key        text        NOT NULL UNIQUE,
    mode       text        NOT NULL CHECK (mode IN ('alone', 'ask', 'never')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Every action of the orchestrator.
CREATE TABLE orchestrator_log (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    source      text        NOT NULL CHECK (source IN ('external', 'built_in')),
    key         text        NOT NULL,
    operation   text        NOT NULL,
    task_id     uuid        REFERENCES tasks (id),
    workflow_id uuid        REFERENCES workflows (id),
    run_id      uuid        REFERENCES runs (id) ON DELETE SET NULL,
    request     jsonb       NOT NULL,
    -- The hash of the operation, its target and its request, so an open
    -- proposal exists once.
    dedupe      bytea       NOT NULL,
    before      jsonb,
    result      jsonb,
    reason      text        NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 1000),
    state       text        NOT NULL CHECK (state IN ('proposed', 'done', 'declined', 'refused', 'failed', 'taken_back')),
    detail      text,
    decided_by  uuid        REFERENCES users (id),
    decided_at  timestamptz,
    comment     text        CHECK (char_length(comment) <= 100000),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX orchestrator_log_task_id_idx ON orchestrator_log (task_id, id DESC);
CREATE INDEX orchestrator_log_proposed_idx ON orchestrator_log (id DESC) WHERE state = 'proposed';
CREATE UNIQUE INDEX orchestrator_log_open_proposal_idx ON orchestrator_log (dedupe) WHERE state = 'proposed';
CREATE INDEX orchestrator_log_workflow_id_idx ON orchestrator_log (workflow_id);
CREATE INDEX orchestrator_log_run_id_idx ON orchestrator_log (run_id);
CREATE INDEX orchestrator_log_decided_by_idx ON orchestrator_log (decided_by);

-- A comment and an answer of the orchestrator have no user.
ALTER TABLE comments ADD COLUMN by_orchestrator boolean NOT NULL DEFAULT false;
ALTER TABLE comments DROP CONSTRAINT comments_check;
ALTER TABLE comments ADD CONSTRAINT comments_author_check CHECK (
    (kind IN ('comment', 'response')) = (user_id IS NOT NULL OR by_orchestrator)
    AND NOT (user_id IS NOT NULL AND by_orchestrator));

ALTER TABLE human_requests ADD COLUMN by_orchestrator boolean NOT NULL DEFAULT false;
ALTER TABLE human_requests DROP CONSTRAINT human_requests_check1;
ALTER TABLE human_requests ADD CONSTRAINT human_requests_answered_check CHECK (
    (answered_by_user_id IS NOT NULL OR by_orchestrator) = (resolution IS NOT DISTINCT FROM 'answered')
    AND NOT (answered_by_user_id IS NOT NULL AND by_orchestrator));

ALTER TABLE tasks DROP CONSTRAINT tasks_created_by_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_created_by_check CHECK (created_by IN ('user', 'agent', 'source', 'orchestrator'));
ALTER TABLE task_dependencies DROP CONSTRAINT task_dependencies_created_by_check;
ALTER TABLE task_dependencies ADD CONSTRAINT task_dependencies_created_by_check CHECK (created_by IN ('user', 'agent', 'orchestrator'));

-- +goose Down
UPDATE task_dependencies SET created_by = 'agent' WHERE created_by = 'orchestrator';
ALTER TABLE task_dependencies DROP CONSTRAINT task_dependencies_created_by_check;
ALTER TABLE task_dependencies ADD CONSTRAINT task_dependencies_created_by_check CHECK (created_by IN ('user', 'agent'));
UPDATE tasks SET created_by = 'agent' WHERE created_by = 'orchestrator';
ALTER TABLE tasks DROP CONSTRAINT tasks_created_by_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_created_by_check CHECK (created_by IN ('user', 'agent', 'source'));
DELETE FROM comments WHERE by_orchestrator;
ALTER TABLE comments DROP CONSTRAINT comments_author_check;
ALTER TABLE comments ADD CONSTRAINT comments_check CHECK ((kind IN ('comment', 'response')) = (user_id IS NOT NULL));
ALTER TABLE comments DROP COLUMN by_orchestrator;
UPDATE human_requests SET resolution = 'canceled', outcome = NULL WHERE by_orchestrator;
ALTER TABLE human_requests DROP CONSTRAINT human_requests_answered_check;
ALTER TABLE human_requests DROP COLUMN by_orchestrator;
ALTER TABLE human_requests ADD CONSTRAINT human_requests_check1 CHECK ((answered_by_user_id IS NOT NULL) = (resolution IS NOT DISTINCT FROM 'answered'));
DROP TABLE orchestrator_log;
DROP TABLE orchestrator_authority;
DROP TABLE orchestrator;
