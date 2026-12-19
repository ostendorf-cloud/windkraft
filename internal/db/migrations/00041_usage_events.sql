-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- One row per request to the model API that an agent of a run made. Claude
-- Code reports each request with its id, so a repeated export of the same
-- request changes nothing.
CREATE TABLE usage_events (
    id                     uuid        PRIMARY KEY DEFAULT uuidv7(),
    run_id                 uuid        NOT NULL REFERENCES runs (id),
    request_id             text        NOT NULL CHECK (request_id <> ''),
    model                  text        NOT NULL CHECK (model <> ''),
    input_tokens           bigint      NOT NULL CHECK (input_tokens >= 0),
    output_tokens          bigint      NOT NULL CHECK (output_tokens >= 0),
    cache_read_tokens      bigint      NOT NULL CHECK (cache_read_tokens >= 0),
    cache_creation_tokens  bigint      NOT NULL CHECK (cache_creation_tokens >= 0),
    -- Millionths of a US dollar at list price. NULL when the agent did not
    -- report a cost.
    cost_micros            bigint      CHECK (cost_micros >= 0),
    duration_ms            bigint      CHECK (duration_ms >= 0),
    query_source           text        NOT NULL DEFAULT '',
    speed                  text        NOT NULL DEFAULT '',
    occurred_at            timestamptz NOT NULL,
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now(),
    -- The unique index also serves the foreign key.
    UNIQUE (run_id, request_id)
);

-- The usage by day reads the events in time order.
CREATE INDEX usage_events_occurred_at_idx ON usage_events (occurred_at);
