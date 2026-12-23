-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- moved_tip_pushed: the run moved the tip of the task branch and the remote
-- branch holds that tip, as the runner reported. A later run of the step may
-- then end without a commit, also when the result of this run was refused.
ALTER TABLE runs ADD COLUMN moved_tip_pushed boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE runs DROP COLUMN moved_tip_pushed;
