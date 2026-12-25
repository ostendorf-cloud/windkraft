-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The runs in a row that ended because the runner shut down or restarted.
ALTER TABLE opinion_jobs ADD COLUMN interruptions integer NOT NULL DEFAULT 0 CHECK (interruptions >= 0);
ALTER TABLE orchestrator_turns ADD COLUMN interruptions integer NOT NULL DEFAULT 0 CHECK (interruptions >= 0);

-- +goose Down
ALTER TABLE orchestrator_turns DROP COLUMN interruptions;
ALTER TABLE opinion_jobs DROP COLUMN interruptions;
