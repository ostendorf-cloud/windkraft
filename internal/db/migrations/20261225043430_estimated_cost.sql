-- SPDX-License-Identifier: Elastic-2.0

-- windkraft estimates from list prices what a run cost whose agent reports
-- tokens and no cost. This adds the marker and estimates the runs of the past
-- once, from the requests that are still stored.

-- +goose Up
-- True for a request whose cost windkraft estimated.
ALTER TABLE usage_events ADD COLUMN cost_estimated boolean NOT NULL DEFAULT false
    CONSTRAINT usage_events_estimated_has_cost CHECK (NOT cost_estimated OR cost_micros IS NOT NULL);
-- How many of the costed requests of the run windkraft estimated. NULL reads as 0.
ALTER TABLE runs ADD COLUMN usage_estimated_requests bigint CHECK (usage_estimated_requests >= 0);

-- A fixed copy of the list prices of internal/provider on 2026-12-25, in US
-- dollars per billion tokens. A later price change does not belong here. Each
-- name is a base name with the suffixes that have the same price.
CREATE TEMPORARY TABLE estimate_prices (
    model       text        NOT NULL,
    valid_from  timestamptz NOT NULL,
    input       numeric     NOT NULL,
    cache_read  numeric     NOT NULL,
    cache_write numeric,
    output      numeric     NOT NULL
) ON COMMIT DROP;
INSERT INTO estimate_prices (model, valid_from, input, cache_read, cache_write, output)
SELECT p.base || s.suffix, p.valid_from::timestamptz, p.input, p.cache_read, p.cache_write, p.output
FROM (VALUES
    -- https://developers.openai.com/api/docs/pricing
    ('gpt-6.3-astra', '{""}', '-infinity', 8000, 400, 10000, 40000),
    ('gpt-6.2-astra', '{""}', '-infinity', 8000, 400, 10000, 40000),
    ('gpt-6-astra', '{""}', '-infinity', 10000, 1000, 12500, 50000),
    ('gpt-6.2-sol', '{""}', '-infinity', 2000, 100, 2500, 10000),
    ('gpt-6.1-sol', '{""}', '-infinity', 2000, 100, 2500, 10000),
    ('gpt-6-sol', '{""}', '-infinity', 2000, 200, 2500, 10000),
    ('gpt-6.1-terra', '{""}', '-infinity', 1000, 50, 1250, 5000),
    ('gpt-6-luna', '{""}', '-infinity', 100, 10, 125, 500),
    ('gpt-5.6-sol', '{""}', '-infinity', 5000, 500, 6250, 30000),
    ('gpt-5.6-terra', '{""}', '-infinity', 2000, 200, 2500, 12000),
    ('gpt-5.6-luna', '{""}', '-infinity', 200, 20, 250, 1200),
    ('gpt-5.5', '{""}', '-infinity', 5000, 500, NULL, 30000),
    -- https://ai.google.dev/gemini-api/docs/pricing
    ('gemini-4-carbon', '{"",-low,-medium,-high,-xhigh}', '-infinity', 4000, 200, NULL, 20000),
    ('gemini-4-neon', '{"",-low,-medium,-high,-xhigh}', '-infinity', 3000, 150, NULL, 15000),
    ('gemini-4-hydrogen', '{"",-low,-medium,-high,-xhigh}', '-infinity', 1500, 75, NULL, 7500),
    ('gemini-3.8-flash', '{-low,-high}', '-infinity', 750, 75, NULL, 3750),
    ('gemini-3.8-flash', '{-low,-high}', '2027-01-01T00:00:00Z', 1500, 150, NULL, 7500),
    ('gemini-3.6-flash', '{-low,-high}', '-infinity', 750, 75, NULL, 3750),
    ('gemini-3.6-flash', '{-low,-high}', '2027-01-01T00:00:00Z', 1500, 150, NULL, 7500),
    ('gemini-3.5-flash-lite', '{""}', '-infinity', 300, 30, NULL, 2500),
    ('gemini-3.1-pro-preview', '{""}', '-infinity', 2000, 200, NULL, 12000),
    ('gemini-3.1-pro-low', '{""}', '-infinity', 2000, 200, NULL, 12000),
    ('gemini-3.1-flash-lite', '{""}', '-infinity', 250, 25, NULL, 1500),
    ('gemini-3-flash-preview', '{""}', '-infinity', 500, 50, NULL, 3000),
    -- https://platform.claude.com/docs/en/about-claude/pricing
    ('claude-opus-5-5', '{"",-low,-medium,-high,-max}', '-infinity', 4000, 200, 5000, 20000),
    ('claude-opus-5-6', '{""}', '-infinity', 4000, 200, 5000, 20000),
    ('claude-sonnet-5-5', '{"",-low,-medium,-high,-max}', '-infinity', 2000, 100, 2500, 10000),
    ('claude-sonnet-5-6', '{""}', '-infinity', 2000, 100, 2500, 10000),
    ('claude-haiku-5-5', '{""}', '-infinity', 100, 10, 125, 500),
    ('claude-fable-5-2', '{""}', '-infinity', 8000, 200, 10000, 40000)
) AS p(base, suffixes, valid_from, input, cache_read, cache_write, output)
CROSS JOIN LATERAL unnest(p.suffixes::text[]) AS s(suffix);

-- The name rule, the rounding and the token cap are those of
-- provider.EstimateCost. The arithmetic is numeric.
UPDATE usage_events AS e
SET cost_micros = c.cost_micros, cost_estimated = true, updated_at = now()
FROM (
    SELECT u.id, round((u.input_tokens::numeric * p.input
                        + u.cache_read_tokens::numeric * p.cache_read
                        + u.cache_creation_tokens::numeric * COALESCE(p.cache_write, p.input)
                        + u.output_tokens::numeric * p.output) / 1000)::bigint AS cost_micros
    FROM usage_events u
    CROSS JOIN LATERAL (
        SELECT * FROM estimate_prices ep
        WHERE ep.model = regexp_replace(regexp_replace(
                  lower(btrim(u.model, E' \t\n\r\f\x0B')), '\[[^\]]*\]$', ''), '-[0-9]{8}$', '')
          AND ep.valid_from <= u.occurred_at
        ORDER BY ep.valid_from DESC
        LIMIT 1
    ) p
    WHERE u.cost_micros IS NULL
      AND greatest(u.input_tokens, u.cache_read_tokens, u.cache_creation_tokens, u.output_tokens) <= 1000000000000
) AS c
WHERE e.id = c.id;

-- A run without usage stays as it is. The costed requests never exceed the
-- requests of the run.
UPDATE runs AS r
SET usage_cost_micros = LEAST(COALESCE(r.usage_cost_micros, 0)::numeric + s.cost_micros, 9223372036854775807)::bigint,
    usage_costed_requests = COALESCE(r.usage_costed_requests, 0)
        + GREATEST(LEAST(s.requests, r.usage_requests - COALESCE(r.usage_costed_requests, 0)), 0),
    usage_estimated_requests = GREATEST(LEAST(s.requests, r.usage_requests - COALESCE(r.usage_costed_requests, 0)), 0),
    updated_at = now()
FROM (
    SELECT run_id, sum(cost_micros) AS cost_micros, count(*) AS requests
    FROM usage_events
    WHERE cost_estimated
    GROUP BY run_id
) AS s
WHERE r.id = s.run_id AND r.usage_requests IS NOT NULL;

-- +goose Down
-- The estimate of a run whose requests expired since then stays in its sum:
-- nothing else holds the amount.
UPDATE runs AS r
SET usage_cost_micros = GREATEST(r.usage_cost_micros - COALESCE((
        SELECT sum(e.cost_micros) FROM usage_events e WHERE e.run_id = r.id AND e.cost_estimated), 0), 0)::bigint,
    usage_costed_requests = GREATEST(r.usage_costed_requests - r.usage_estimated_requests, 0),
    updated_at = now()
WHERE r.usage_estimated_requests > 0;
UPDATE usage_events SET cost_micros = NULL, cost_estimated = false, updated_at = now() WHERE cost_estimated;
ALTER TABLE usage_events DROP COLUMN cost_estimated;
ALTER TABLE runs DROP COLUMN usage_estimated_requests;
