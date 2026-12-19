-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- The sums of the requests of a run. They stay when the single requests in
-- usage_events are deleted after their retention. NULL means the runner
-- reported no usage.
ALTER TABLE runs
    ADD COLUMN usage_requests              bigint CHECK (usage_requests >= 0),
    ADD COLUMN usage_costed_requests       bigint CHECK (usage_costed_requests >= 0),
    ADD COLUMN usage_input_tokens          bigint CHECK (usage_input_tokens >= 0),
    ADD COLUMN usage_output_tokens         bigint CHECK (usage_output_tokens >= 0),
    ADD COLUMN usage_cache_read_tokens     bigint CHECK (usage_cache_read_tokens >= 0),
    ADD COLUMN usage_cache_creation_tokens bigint CHECK (usage_cache_creation_tokens >= 0),
    -- Millionths of a US dollar at list price.
    ADD COLUMN usage_cost_micros           bigint CHECK (usage_cost_micros >= 0),
    ADD COLUMN usage_models                text[];
