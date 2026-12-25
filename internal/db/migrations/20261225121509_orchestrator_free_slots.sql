-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Free runner slots wake the orchestrator, so that it starts from the backlog.
ALTER TABLE orchestrator_events
    DROP CONSTRAINT orchestrator_events_kind_check,
    ADD CONSTRAINT orchestrator_events_kind_check CHECK (kind IN ('message', 'person_decided', 'task_waiting',
        'task_attention', 'task_done', 'task_canceled', 'run_slow', 'release_done', 'release_held', 'time', 'fallback',
        'round_ended', 'release_published', 'free_slots')) NOT VALID;
ALTER TABLE orchestrator_events VALIDATE CONSTRAINT orchestrator_events_kind_check;

-- +goose Down
DELETE FROM orchestrator_events WHERE kind = 'free_slots';
ALTER TABLE orchestrator_events
    DROP CONSTRAINT orchestrator_events_kind_check,
    ADD CONSTRAINT orchestrator_events_kind_check CHECK (kind IN ('message', 'person_decided', 'task_waiting',
        'task_attention', 'task_done', 'task_canceled', 'run_slow', 'release_done', 'release_held', 'time', 'fallback',
        'round_ended', 'release_published'));
