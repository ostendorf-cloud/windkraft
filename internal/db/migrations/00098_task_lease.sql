-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The lease says which runner is responsible for a task. It rises every time the
-- runner of the task changes, so a frame of a runner that was replaced carries a
-- lower number and the server drops it. The runner asks the server to confirm
-- the lease before it pushes or merges.
ALTER TABLE tasks ADD COLUMN lease bigint NOT NULL DEFAULT 0 CHECK (lease >= 0);

-- The run whose push of the branch the server confirmed. A runner can be lost
-- between the push and its report, and the next runner must accept the branch.
-- It is cleared when that run reports that it did not push, and by a rename.
ALTER TABLE tasks ADD COLUMN push_confirmed_run uuid;

-- The rule of a project for what the runner may push: require_signoff,
-- require_signature and blocked_paths. An empty object pushes everything.
ALTER TABLE projects ADD COLUMN push_rule jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(push_rule) = 'object');
