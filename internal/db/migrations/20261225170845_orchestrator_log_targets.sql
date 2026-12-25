-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The project or runner an action of the orchestrator is about (task actions
-- name their task already). Nullable without a default, so the server of the
-- release before still writes the table. A deleted runner keeps its row, so the
-- foreign key blocks no delete.
ALTER TABLE orchestrator_log
    ADD COLUMN project_id uuid REFERENCES projects (id),
    ADD COLUMN runner_id  uuid REFERENCES runners (id);
CREATE INDEX orchestrator_log_project_id_idx ON orchestrator_log (project_id);
CREATE INDEX orchestrator_log_runner_id_idx ON orchestrator_log (runner_id);

-- +goose Down
ALTER TABLE orchestrator_log
    DROP COLUMN project_id,
    DROP COLUMN runner_id;
