-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The identity of the hand-written diff of the branch after a run, as the runner
-- computed it. A judging step keeps the identity it approved and the outcome it
-- gave, so it is not run again while the identity stays the same.
ALTER TABLE runs ADD COLUMN diff_identity text;
ALTER TABLE task_step_counters ADD COLUMN approval_identity text;
ALTER TABLE task_step_counters ADD COLUMN approval_outcome text;

-- +goose Down
ALTER TABLE task_step_counters DROP COLUMN approval_outcome;
ALTER TABLE task_step_counters DROP COLUMN approval_identity;
ALTER TABLE runs DROP COLUMN diff_identity;
