-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A round of opinions the orchestrator asked for wakes a turn when it ends.
ALTER TABLE orchestrator_events
    ADD COLUMN opinion_round_id uuid REFERENCES opinion_rounds (id) ON DELETE CASCADE,
    DROP CONSTRAINT orchestrator_events_kind_check,
    ADD CONSTRAINT orchestrator_events_kind_check CHECK (kind IN ('message', 'person_decided', 'task_waiting',
        'task_attention', 'task_done', 'task_canceled', 'run_slow', 'release_done', 'release_held', 'time', 'fallback',
        'round_ended')) NOT VALID;
ALTER TABLE orchestrator_events VALIDATE CONSTRAINT orchestrator_events_kind_check;
CREATE INDEX orchestrator_events_opinion_round_id_idx ON orchestrator_events (opinion_round_id);

-- +goose Down
DELETE FROM orchestrator_events WHERE kind = 'round_ended';
ALTER TABLE orchestrator_events
    DROP COLUMN opinion_round_id,
    DROP CONSTRAINT orchestrator_events_kind_check,
    ADD CONSTRAINT orchestrator_events_kind_check CHECK (kind IN ('message', 'person_decided', 'task_waiting',
        'task_attention', 'task_done', 'task_canceled', 'run_slow', 'release_done', 'release_held', 'time', 'fallback'));
