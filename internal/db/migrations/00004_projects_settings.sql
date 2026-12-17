-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
CREATE TABLE projects (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    name           text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    repository_url text        NOT NULL CHECK (
        char_length(repository_url) <= 300
        AND repository_url ~ '^(git@github\.com:|https://github\.com/)[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9._-]+(\.git)?$'
    ),
    default_branch text        NOT NULL DEFAULT 'main' CHECK (char_length(default_branch) BETWEEN 1 AND 200),
    workflow_id    uuid        NOT NULL REFERENCES workflows (id),
    archived       boolean     NOT NULL DEFAULT false,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX projects_workflow_id_idx ON projects (workflow_id);
CREATE INDEX projects_name_id_idx ON projects (name, id);

-- The runners that may work on a project. No row means every runner.
CREATE TABLE project_runners (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    runner_id  uuid        NOT NULL REFERENCES runners (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, runner_id)
);

CREATE INDEX project_runners_runner_id_idx ON project_runners (runner_id);

-- One row for the whole instance.
CREATE TABLE settings (
    singleton                  boolean     PRIMARY KEY DEFAULT true CHECK (singleton),
    scheduler_paused           boolean     NOT NULL DEFAULT false,
    suggestion_project_tool    uuid        REFERENCES projects (id),
    suggestion_project_prompt  uuid        REFERENCES projects (id),
    suggestion_project_skill   uuid        REFERENCES projects (id),
    created_at                 timestamptz NOT NULL DEFAULT now(),
    updated_at                 timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX settings_suggestion_project_tool_idx ON settings (suggestion_project_tool);
CREATE INDEX settings_suggestion_project_prompt_idx ON settings (suggestion_project_prompt);
CREATE INDEX settings_suggestion_project_skill_idx ON settings (suggestion_project_skill);

INSERT INTO settings (singleton) VALUES (true);
