-- SPDX-License-Identifier: Elastic-2.0

-- The usage of agent sessions outside windkraft: the computers that report and
-- the single requests they reported. A request has no run, so it counts in no
-- budget, limit or metric. WINDKRAFT_USAGE_RETENTION does not delete the
-- requests: nothing else holds their numbers.

-- +goose Up
CREATE TABLE usage_reporters (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    user_id        uuid        NOT NULL REFERENCES users (id),
    name           text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    account        text        NOT NULL CHECK (account ~ '^[a-z0-9][a-z0-9._-]*$' AND char_length(account) <= 60),
    agent_type     text        NOT NULL DEFAULT 'claude' CHECK (agent_type IN ('claude', 'codex', 'opencode', 'antigravity')),
    -- NULL once revoked. The row stays with its numbers.
    token_hash     bytea       UNIQUE CHECK (octet_length(token_hash) = 32),
    last_report_at timestamptz,
    revoked_at     timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX usage_reporters_user_id_idx ON usage_reporters (user_id);

CREATE TABLE external_requests (
    id                      uuid        PRIMARY KEY DEFAULT uuidv7(),
    reporter_id             uuid        NOT NULL REFERENCES usage_reporters (id),
    -- SHA-256 of the request ID, over all reporters, so a computer that is set
    -- up again counts nothing twice.
    request_hash            bytea       NOT NULL UNIQUE CHECK (octet_length(request_hash) = 32),
    session_hash            bytea       NOT NULL CHECK (octet_length(session_hash) = 32),
    model                   text        NOT NULL CHECK (char_length(model) BETWEEN 1 AND 200),
    input_tokens            bigint      NOT NULL CHECK (input_tokens >= 0),
    output_tokens           bigint      NOT NULL CHECK (output_tokens >= 0),
    cache_read_tokens       bigint      NOT NULL CHECK (cache_read_tokens >= 0),
    cache_creation_tokens   bigint      NOT NULL CHECK (cache_creation_tokens >= 0),
    -- NULL for a model without a price.
    cost_micros             bigint      CHECK (cost_micros >= 0),
    input_cost_micros       bigint      CHECK (input_cost_micros >= 0),
    output_cost_micros      bigint      CHECK (output_cost_micros >= 0),
    cache_read_cost_micros  bigint      CHECK (cache_read_cost_micros >= 0),
    cache_write_cost_micros bigint      CHECK (cache_write_cost_micros >= 0),
    -- Negative when writing to the cache cost more than reading from it saved.
    cache_saved_micros      bigint,
    occurred_at             timestamptz NOT NULL,
    created_at              timestamptz NOT NULL DEFAULT now(),
    updated_at              timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX external_requests_reporter_id_occurred_at_idx ON external_requests (reporter_id, occurred_at);
-- Finds the models of a computer, of which it reports only so many.
CREATE INDEX external_requests_reporter_id_model_idx ON external_requests (reporter_id, model);
CREATE INDEX external_requests_occurred_at_idx ON external_requests (occurred_at);

-- +goose Down
DROP TABLE external_requests;
DROP TABLE usage_reporters;
