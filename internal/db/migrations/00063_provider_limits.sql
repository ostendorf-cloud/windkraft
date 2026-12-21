-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- An account has several limits: the five hour window, the week and one per
-- model. A runner reads them from the program of the account. The one reading
-- of the quota per account goes away.
ALTER TABLE provider_accounts DROP COLUMN quota_left_percent;
ALTER TABLE provider_accounts DROP COLUMN quota_observed_at;

CREATE TABLE provider_account_limits (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    account_id  uuid        NOT NULL REFERENCES provider_accounts (id) ON DELETE CASCADE,
    -- five_hour, week or model:<name>.
    "window"    text        NOT NULL CHECK ("window" ~ '^(five_hour|week|model:[A-Za-z0-9][A-Za-z0-9._ :/+-]{0,79})$'),
    -- Null when the program shows no value. unavailable says why.
    left_percent integer    CHECK (left_percent BETWEEN 0 AND 100),
    resets_at   timestamptz,
    observed_at timestamptz NOT NULL,
    unavailable text        CHECK (unavailable IN ('not_reported', 'program_has_no_reading', 'api_key', 'read_failed')),
    CHECK ((left_percent IS NULL) = (unavailable IS NOT NULL)),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (account_id, "window")
);
