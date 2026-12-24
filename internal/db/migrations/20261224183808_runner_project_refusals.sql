-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A runner whose check of a repository failed gets no run of that project until
-- refused_until, or until it connects again.
CREATE TABLE runner_project_refusals (
    runner_id     uuid        NOT NULL REFERENCES runners (id) ON DELETE CASCADE,
    project_id    uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    reason        text        NOT NULL,
    refused_until timestamptz NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (runner_id, project_id)
);

CREATE INDEX runner_project_refusals_project_id_idx ON runner_project_refusals (project_id);

-- +goose Down
DROP TABLE runner_project_refusals;
