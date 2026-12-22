-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- target_release is what is planned, "next" or a version. released_in is the
-- published version that contains the task: only publishing writes it.
ALTER TABLE tasks ADD COLUMN target_release text
    CHECK (target_release ~ '^(next|(0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8}))$');
ALTER TABLE tasks ADD COLUMN released_in text
    CHECK (released_in ~ '^(0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8})$');
CREATE INDEX tasks_target_release_idx ON tasks (project_id, target_release) WHERE target_release IS NOT NULL;
CREATE INDEX tasks_released_in_idx ON tasks (project_id, released_in) WHERE released_in IS NOT NULL;

-- The published versions only. A planned version exists because a task names it.
CREATE TABLE project_releases (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    version text NOT NULL
        CHECK (version ~ '^(0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8})$'),
    published_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, version)
);

-- +goose Down
DROP TABLE project_releases;
DROP INDEX tasks_released_in_idx;
DROP INDEX tasks_target_release_idx;
ALTER TABLE tasks DROP COLUMN released_in;
ALTER TABLE tasks DROP COLUMN target_release;
