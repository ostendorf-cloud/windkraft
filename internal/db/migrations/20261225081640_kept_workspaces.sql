-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The runners that keep the workspace of a task that moved away from them, because
-- it may hold work that was not pushed. The rows go when the task is done or canceled.
CREATE TABLE kept_workspaces (
    task_id    uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    runner_id  uuid        NOT NULL REFERENCES runners (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, runner_id)
);

CREATE INDEX kept_workspaces_runner_id_idx ON kept_workspaces (runner_id);

-- +goose Down
DROP TABLE kept_workspaces;
