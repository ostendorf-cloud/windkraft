-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- Whether the host of a runner is signed in to the agent program of a capacity.
-- The state is what the runner reported: no link, no code and no token is ever
-- stored. A host that reports nothing stays unknown.
ALTER TABLE runner_capacities
    ADD COLUMN sign_in_state      text        NOT NULL DEFAULT 'unknown' CHECK (sign_in_state IN ('signed_in', 'signed_out', 'unknown')),
    ADD COLUMN sign_in_kind       text        CHECK (sign_in_kind IN ('subscription', 'api_key')),
    ADD COLUMN sign_in_ends_at    timestamptz,
    ADD COLUMN sign_in_reason     text        CHECK (char_length(sign_in_reason) <= 40),
    ADD COLUMN sign_in_checked_at timestamptz;
