-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A delivery to a session outside is a turn without a run (decisions/0009).
-- wait_id names the wait that took it, and interrupted_from the first turn of
-- the unfinished ones it took over, so that the brief says what was done since.
ALTER TABLE orchestrator_turns
    ADD COLUMN source text NOT NULL DEFAULT 'built_in' CHECK (source IN ('built_in', 'external')),
    ADD COLUMN wait_id uuid,
    ADD COLUMN interrupted_from uuid REFERENCES orchestrator_turns (id),
    ADD CONSTRAINT orchestrator_turns_external_check
        CHECK (source <> 'external' OR (run_id IS NULL AND wait_id IS NOT NULL));
CREATE INDEX orchestrator_turns_interrupted_from_idx ON orchestrator_turns (interrupted_from);

-- The newest wait of a session outside and when it asked last.
ALTER TABLE orchestrator
    ADD COLUMN wait_id uuid,
    ADD COLUMN wait_seen_at timestamptz;

-- +goose Down
-- Without the source an open turn from outside would look like one that waits
-- for a run.
UPDATE orchestrator_turns SET state = 'dropped', updated_at = now()
WHERE source = 'external' AND state IN ('waiting', 'running', 'performing');
ALTER TABLE orchestrator DROP COLUMN wait_id, DROP COLUMN wait_seen_at;
ALTER TABLE orchestrator_turns
    DROP CONSTRAINT orchestrator_turns_external_check,
    DROP COLUMN source,
    DROP COLUMN wait_id,
    DROP COLUMN interrupted_from;
