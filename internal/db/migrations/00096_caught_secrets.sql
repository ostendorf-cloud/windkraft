-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A secret a runner caught, until a person closes it in the inbox. The value is
-- never stored: the item names the login to replace.
CREATE TABLE caught_secrets (
    id                  uuid        PRIMARY KEY DEFAULT uuidv7(),
    source              text        NOT NULL CHECK (source IN ('github_login', 'runner_token', 'variable', 'pattern')),
    -- The variable, or the kind of token of a pattern match. Empty otherwise.
    name                text        NOT NULL DEFAULT '' CHECK (char_length(name) <= 100),
    runner_id           uuid        NOT NULL REFERENCES runners (id),
    run_id              uuid        NOT NULL REFERENCES runs (id),
    -- NULL for a run of a chat or of the sorting.
    task_id             uuid        REFERENCES tasks (id),
    caught_at           timestamptz NOT NULL,
    closed_at           timestamptz,
    closed_by_user_id   uuid        REFERENCES users (id),
    resolution          text        CHECK (resolution IN ('replaced', 'not_a_login')),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT caught_secrets_closed_check CHECK (num_nulls(closed_at, closed_by_user_id, resolution) IN (0, 3)),
    -- Every other source is a login windkraft knows.
    CONSTRAINT caught_secrets_not_a_login_check CHECK (resolution IS DISTINCT FROM 'not_a_login' OR source = 'pattern')
);

-- One login has at most one open item on a runner.
CREATE UNIQUE INDEX caught_secrets_open_idx ON caught_secrets (runner_id, source, name) WHERE closed_at IS NULL;
CREATE INDEX caught_secrets_runner_id_idx ON caught_secrets (runner_id);
CREATE INDEX caught_secrets_run_id_idx ON caught_secrets (run_id);
CREATE INDEX caught_secrets_task_id_idx ON caught_secrets (task_id);
CREATE INDEX caught_secrets_closed_by_user_id_idx ON caught_secrets (closed_by_user_id);

-- +goose Down
DROP TABLE caught_secrets;
