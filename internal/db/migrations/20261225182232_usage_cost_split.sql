-- SPDX-License-Identifier: Elastic-2.0

-- The cost of a run by kind of token and what the cache saved. This adds the
-- columns and splits once the runs of the past, from the requests that are still
-- stored. A request that is gone leaves its part of the cost not split.

-- +goose Up
-- How many requests of the run have a cost that is split. NULL reads as 0, and
-- NULL in the other columns as "not split".
ALTER TABLE runs
    ADD COLUMN usage_split_requests bigint CHECK (usage_split_requests >= 0),
    ADD COLUMN usage_input_cost_micros bigint CHECK (usage_input_cost_micros >= 0),
    ADD COLUMN usage_output_cost_micros bigint CHECK (usage_output_cost_micros >= 0),
    ADD COLUMN usage_cache_read_cost_micros bigint CHECK (usage_cache_read_cost_micros >= 0),
    ADD COLUMN usage_cache_write_cost_micros bigint CHECK (usage_cache_write_cost_micros >= 0),
    -- Negative when writing to the cache cost more than reading from it saved.
    ADD COLUMN usage_cache_saved_micros bigint;

-- A fixed copy of the list prices of internal/provider on 2026-12-25, in US
-- dollars per billion tokens, with the price of the cache writes that last the
-- longest. A later price change does not belong here. Each name is a base name
-- with the suffixes that have the same price.
CREATE TEMPORARY TABLE split_prices (
    model       text        NOT NULL,
    valid_from  timestamptz NOT NULL,
    input       numeric     NOT NULL,
    cache_read  numeric     NOT NULL,
    cache_write numeric,
    cache_write_long numeric,
    output      numeric     NOT NULL
) ON COMMIT DROP;
INSERT INTO split_prices (model, valid_from, input, cache_read, cache_write, cache_write_long, output)
SELECT p.base || s.suffix, p.valid_from::timestamptz, p.input, p.cache_read, p.cache_write, p.cache_write_long, p.output
FROM (VALUES
    -- https://developers.openai.com/api/docs/pricing
    ('gpt-6.3-astra', '{""}', '-infinity', 8000, 400, 10000, NULL, 40000),
    ('gpt-6.2-astra', '{""}', '-infinity', 8000, 400, 10000, NULL, 40000),
    ('gpt-6-astra', '{""}', '-infinity', 10000, 1000, 12500, NULL, 50000),
    ('gpt-6.2-sol', '{""}', '-infinity', 2000, 100, 2500, NULL, 10000),
    ('gpt-6.1-sol', '{""}', '-infinity', 2000, 100, 2500, NULL, 10000),
    ('gpt-6-sol', '{""}', '-infinity', 2000, 200, 2500, NULL, 10000),
    ('gpt-6.1-terra', '{""}', '-infinity', 1000, 50, 1250, NULL, 5000),
    ('gpt-6-luna', '{""}', '-infinity', 100, 10, 125, NULL, 500),
    ('gpt-5.6-sol', '{""}', '-infinity', 5000, 500, 6250, NULL, 30000),
    ('gpt-5.6-terra', '{""}', '-infinity', 2000, 200, 2500, NULL, 12000),
    ('gpt-5.6-luna', '{""}', '-infinity', 200, 20, 250, NULL, 1200),
    ('gpt-5.5', '{""}', '-infinity', 5000, 500, NULL, NULL, 30000),
    -- https://ai.google.dev/gemini-api/docs/pricing
    ('gemini-4-carbon', '{"",-low,-medium,-high,-xhigh}', '-infinity', 4000, 200, NULL, NULL, 20000),
    ('gemini-4-neon', '{"",-low,-medium,-high,-xhigh}', '-infinity', 3000, 150, NULL, NULL, 15000),
    ('gemini-4-hydrogen', '{"",-low,-medium,-high,-xhigh}', '-infinity', 1500, 75, NULL, NULL, 7500),
    ('gemini-3.8-flash', '{-low,-high}', '-infinity', 750, 75, NULL, NULL, 3750),
    ('gemini-3.8-flash', '{-low,-high}', '2027-01-01T00:00:00Z', 1500, 150, NULL, NULL, 7500),
    ('gemini-3.6-flash', '{-low,-high}', '-infinity', 750, 75, NULL, NULL, 3750),
    ('gemini-3.6-flash', '{-low,-high}', '2027-01-01T00:00:00Z', 1500, 150, NULL, NULL, 7500),
    ('gemini-3.5-flash-lite', '{""}', '-infinity', 300, 30, NULL, NULL, 2500),
    ('gemini-3.1-pro-preview', '{""}', '-infinity', 2000, 200, NULL, NULL, 12000),
    ('gemini-3.1-pro-low', '{""}', '-infinity', 2000, 200, NULL, NULL, 12000),
    ('gemini-3.1-flash-lite', '{""}', '-infinity', 250, 25, NULL, NULL, 1500),
    ('gemini-3-flash-preview', '{""}', '-infinity', 500, 50, NULL, NULL, 3000),
    -- https://platform.claude.com/docs/en/about-claude/pricing
    ('claude-opus-5-5', '{"",-low,-medium,-high,-max}', '-infinity', 4000, 200, 5000, 8000, 20000),
    ('claude-opus-5-6', '{""}', '-infinity', 4000, 200, 5000, 8000, 20000),
    ('claude-sonnet-5-5', '{"",-low,-medium,-high,-max}', '-infinity', 2000, 100, 2500, 4000, 10000),
    ('claude-sonnet-5-6', '{""}', '-infinity', 2000, 100, 2500, 4000, 10000),
    ('claude-haiku-5-5', '{""}', '-infinity', 100, 10, 125, 200, 500),
    ('claude-fable-5-2', '{""}', '-infinity', 8000, 200, 10000, 16000, 40000)
) AS p(base, suffixes, valid_from, input, cache_read, cache_write, cache_write_long, output)
CROSS JOIN LATERAL unnest(p.suffixes::text[]) AS s(suffix);

-- The rule is that of provider.SplitCost, in numeric. div cuts toward zero,
-- and every number it divides is positive, so it rounds half up as Go does.
WITH weights AS (
    SELECT u.run_id, u.cost_micros::numeric AS cost,
        u.input_tokens::numeric * p.input AS wi,
        u.cache_read_tokens::numeric * p.cache_read AS wr,
        u.output_tokens::numeric * p.output AS wo,
        u.cache_creation_tokens::numeric * COALESCE(p.cache_write, p.input) AS ww_short,
        u.cache_creation_tokens::numeric
            * GREATEST(COALESCE(p.cache_write, p.input), COALESCE(p.cache_write_long, 0)) AS ww_long,
        (u.input_tokens::numeric + u.cache_read_tokens + u.cache_creation_tokens) * p.input AS uncached
    FROM usage_events u
    JOIN runs r ON r.id = u.run_id AND r.usage_requests IS NOT NULL
    CROSS JOIN LATERAL (
        SELECT * FROM split_prices sp
        WHERE sp.model = regexp_replace(regexp_replace(
                  lower(btrim(u.model, E' \t\n\r\f\x0B')), '\[[^\]]*\]$', ''), '-[0-9]{8}$', '')
          AND sp.valid_from <= u.occurred_at
        ORDER BY sp.valid_from DESC
        LIMIT 1
    ) p
    WHERE u.cost_micros BETWEEN 0 AND 1000000000000000
      AND greatest(u.input_tokens, u.cache_read_tokens, u.cache_creation_tokens, u.output_tokens) <= 1000000000000
), totals AS (
    SELECT w.*, c.ww, w.wi + w.wr + c.ww + w.wo AS total
    FROM weights w
    CROSS JOIN LATERAL (
        SELECT LEAST(GREATEST(w.cost * 1000 - w.wi - w.wr - w.wo, w.ww_short), w.ww_long) AS ww
    ) c
), bounds AS (
    -- The cost up to the end of each part, so the parts add up to the cost.
    SELECT run_id, cost,
        div(2 * cost * wi + total, 2 * total) AS to_input,
        div(2 * cost * (wi + wr) + total, 2 * total) AS to_read,
        div(2 * cost * (wi + wr + ww) + total, 2 * total) AS to_write,
        div(2 * cost * (uncached + wo) + total, 2 * total) - cost AS saved
    FROM totals
    WHERE total > 0
), sums AS (
    SELECT run_id, count(*) AS requests,
        sum(to_input) AS input,
        sum(cost - to_write) AS output,
        sum(to_read - to_input) AS cache_read,
        sum(to_write - to_read) AS cache_write,
        sum(saved) AS saved
    FROM bounds
    GROUP BY run_id
)
UPDATE runs AS r
SET usage_split_requests = LEAST(s.requests, r.usage_requests),
    usage_input_cost_micros = LEAST(s.input, 9223372036854775807)::bigint,
    usage_output_cost_micros = LEAST(s.output, 9223372036854775807)::bigint,
    usage_cache_read_cost_micros = LEAST(s.cache_read, 9223372036854775807)::bigint,
    usage_cache_write_cost_micros = LEAST(s.cache_write, 9223372036854775807)::bigint,
    usage_cache_saved_micros = GREATEST(LEAST(s.saved, 9223372036854775807), -9223372036854775808)::bigint,
    updated_at = now()
FROM sums s
WHERE r.id = s.run_id;

-- +goose Down
ALTER TABLE runs
    DROP COLUMN usage_split_requests,
    DROP COLUMN usage_input_cost_micros,
    DROP COLUMN usage_output_cost_micros,
    DROP COLUMN usage_cache_read_cost_micros,
    DROP COLUMN usage_cache_write_cost_micros,
    DROP COLUMN usage_cache_saved_micros;
