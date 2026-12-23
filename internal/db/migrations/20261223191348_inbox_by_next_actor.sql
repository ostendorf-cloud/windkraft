-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A waiting item says who acts next: a person or the orchestrator (decisions/0009).
ALTER TABLE tasks
    DROP CONSTRAINT tasks_attention_audience_check,
    ALTER COLUMN attention_audience SET DEFAULT 'person';
UPDATE tasks SET attention_audience = CASE attention_audience WHEN 'owner' THEN 'person' ELSE 'orchestrator' END;
ALTER TABLE tasks ADD CONSTRAINT tasks_attention_audience_check CHECK (attention_audience IN ('person', 'orchestrator'));

ALTER TABLE tasks RENAME COLUMN escalation_reason TO passed_on_reason;
ALTER TABLE tasks RENAME CONSTRAINT tasks_escalation_reason_check TO tasks_passed_on_reason_check;
-- Why a waiting item needs a person. While the orchestrator is off, 'authority'
-- is never set and an item without another reason has null.
ALTER TABLE tasks ADD COLUMN person_reason text
    CHECK (person_reason IN ('passed_on', 'action', 'person_only', 'limit', 'authority'));
UPDATE tasks SET person_reason = 'passed_on' WHERE passed_on_reason IS NOT NULL;

UPDATE task_stays SET audience = CASE audience WHEN 'owner' THEN 'person' ELSE 'orchestrator' END, updated_at = now()
WHERE audience IN ('owner', 'operator');

ALTER TABLE users RENAME COLUMN notify_operator TO notify_orchestrator;

ALTER TABLE notifications
    DROP CONSTRAINT notifications_audience_check,
    DROP CONSTRAINT notifications_reason_check,
    DROP CONSTRAINT notifications_subject_check,
    ALTER COLUMN audience SET DEFAULT 'orchestrator';
UPDATE notifications SET audience = CASE audience WHEN 'owner' THEN 'person' ELSE 'orchestrator' END;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_audience_check CHECK (audience IN ('person', 'orchestrator')),
    ADD CONSTRAINT notifications_reason_check
        CHECK (reason IN ('human_step', 'needs_attention', 'login', 'host_key', 'network', 'disk', 'preflight', 'secret_caught', 'default_branch_red', 'proposal')),
    -- A proposal of the orchestrator may be about no task, such as a new one.
    ADD CONSTRAINT notifications_subject_check CHECK (
        CASE WHEN kind = 'runner_not_ready'
             THEN runner_id IS NOT NULL AND task_id IS NULL AND project_id IS NULL AND task_number IS NULL
             WHEN reason IN ('secret_caught', 'proposal')
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) IN (0, 3)
             ELSE runner_id IS NULL AND task_id IS NOT NULL AND project_id IS NOT NULL AND task_number IS NOT NULL
        END);

UPDATE comments SET code = 'passed_on' WHERE code = 'escalated';
UPDATE orchestrator_log SET operation = 'passOnTask', updated_at = now() WHERE operation = 'escalateTask';

-- +goose Down
UPDATE orchestrator_log SET operation = 'escalateTask', updated_at = now() WHERE operation = 'passOnTask';
UPDATE comments SET code = 'escalated' WHERE code = 'passed_on';

DELETE FROM notifications WHERE reason = 'proposal';
ALTER TABLE notifications
    DROP CONSTRAINT notifications_audience_check,
    DROP CONSTRAINT notifications_reason_check,
    DROP CONSTRAINT notifications_subject_check,
    ALTER COLUMN audience SET DEFAULT 'operator';
UPDATE notifications SET audience = CASE audience WHEN 'person' THEN 'owner' ELSE 'operator' END;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_audience_check CHECK (audience IN ('owner', 'operator')),
    ADD CONSTRAINT notifications_reason_check
        CHECK (reason IN ('human_step', 'needs_attention', 'login', 'host_key', 'network', 'disk', 'preflight', 'secret_caught', 'default_branch_red')),
    ADD CONSTRAINT notifications_subject_check CHECK (
        CASE WHEN kind = 'runner_not_ready'
             THEN runner_id IS NOT NULL AND task_id IS NULL AND project_id IS NULL AND task_number IS NULL
             WHEN reason = 'secret_caught'
             THEN runner_id IS NULL AND num_nulls(task_id, project_id, task_number) IN (0, 3)
             ELSE runner_id IS NULL AND task_id IS NOT NULL AND project_id IS NOT NULL AND task_number IS NOT NULL
        END);

ALTER TABLE users RENAME COLUMN notify_orchestrator TO notify_operator;

UPDATE task_stays SET audience = CASE audience WHEN 'person' THEN 'owner' ELSE 'operator' END, updated_at = now()
WHERE audience IN ('person', 'orchestrator');

ALTER TABLE tasks DROP COLUMN person_reason;
ALTER TABLE tasks RENAME CONSTRAINT tasks_passed_on_reason_check TO tasks_escalation_reason_check;
ALTER TABLE tasks RENAME COLUMN passed_on_reason TO escalation_reason;
ALTER TABLE tasks
    DROP CONSTRAINT tasks_attention_audience_check,
    ALTER COLUMN attention_audience SET DEFAULT 'operator';
UPDATE tasks SET attention_audience = CASE attention_audience WHEN 'person' THEN 'owner' ELSE 'operator' END;
ALTER TABLE tasks ADD CONSTRAINT tasks_attention_audience_check CHECK (attention_audience IN ('owner', 'operator'));
