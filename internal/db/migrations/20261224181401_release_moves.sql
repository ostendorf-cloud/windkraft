-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Every change of the target release of a task. from_release and to_release are
-- "next", a version or null for no release. A publication that turns "next" into
-- its version renames it here too, so a move stays with its release.
CREATE TABLE task_release_moves (
    id              uuid        PRIMARY KEY DEFAULT uuidv7(),
    task_id         uuid        NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    from_release    text,
    to_release      text,
    user_id         uuid        REFERENCES users (id),
    by_orchestrator boolean     NOT NULL DEFAULT false,
    reason          text        CHECK (char_length(reason) BETWEEN 1 AND 1000),
    -- The newest move of a task has the highest write_order: the clock can step.
    write_order     bigint      NOT NULL DEFAULT nextval('write_order'),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CHECK ((user_id IS NOT NULL) <> by_orchestrator)
);

CREATE INDEX task_release_moves_task_id_idx ON task_release_moves (task_id, write_order);
CREATE INDEX task_release_moves_user_id_idx ON task_release_moves (user_id);

-- The publication of a version wakes the orchestrator.
ALTER TABLE orchestrator_events
    DROP CONSTRAINT orchestrator_events_kind_check,
    ADD CONSTRAINT orchestrator_events_kind_check CHECK (kind IN ('message', 'person_decided', 'task_waiting',
        'task_attention', 'task_done', 'task_canceled', 'run_slow', 'release_done', 'release_held', 'time', 'fallback',
        'round_ended', 'release_published')) NOT VALID;
ALTER TABLE orchestrator_events VALIDATE CONSTRAINT orchestrator_events_kind_check;

-- A ready or held release was only written into the notes until now. Each is
-- checked once more, so that it is announced.
UPDATE orchestrator_release_marks SET noted = false, updated_at = now() WHERE noted;

-- +goose Down
-- The marks of the releases stay as they are: what was noted is not known.
DELETE FROM orchestrator_events WHERE kind = 'release_published';
ALTER TABLE orchestrator_events
    DROP CONSTRAINT orchestrator_events_kind_check,
    ADD CONSTRAINT orchestrator_events_kind_check CHECK (kind IN ('message', 'person_decided', 'task_waiting',
        'task_attention', 'task_done', 'task_canceled', 'run_slow', 'release_done', 'release_held', 'time', 'fallback',
        'round_ended'));
DROP TABLE task_release_moves;
