-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A task whose start frame is above the limit of a frame needs attention.
ALTER TABLE tasks DROP CONSTRAINT tasks_attention_reason_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_attention_reason_check CHECK (attention_reason IN (
    'run_failed', 'visit_limit', 'step_missing', 'stopped', 'runner_lost', 'check_timeout', 'check_error',
    'agent_blocked', 'limit_reached', 'dependency_canceled', 'brief_too_large'));

-- +goose Down
UPDATE tasks SET attention_reason = 'stopped' WHERE attention_reason = 'brief_too_large';
ALTER TABLE tasks DROP CONSTRAINT tasks_attention_reason_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_attention_reason_check CHECK (attention_reason IN (
    'run_failed', 'visit_limit', 'step_missing', 'stopped', 'runner_lost', 'check_timeout', 'check_error',
    'agent_blocked', 'limit_reached', 'dependency_canceled'));
