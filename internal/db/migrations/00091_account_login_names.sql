-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- An account can be renamed. The login directory of a further account stays on
-- the host, so the account keeps the name of it here and a capacity no longer
-- has to name its login like its account.
ALTER TABLE runner_capacities DROP CONSTRAINT runner_capacities_check;

ALTER TABLE provider_accounts ADD COLUMN login_name text;
-- Every login directory that exists is named like its account.
UPDATE provider_accounts SET login_name = name;
ALTER TABLE provider_accounts ALTER COLUMN login_name SET NOT NULL;
ALTER TABLE provider_accounts ADD CONSTRAINT provider_accounts_login_name_key UNIQUE (login_name);
ALTER TABLE provider_accounts ADD CONSTRAINT provider_accounts_login_name_check
    CHECK (login_name ~ '^[a-z0-9][a-z0-9._-]*$' AND char_length(login_name) <= 60);

-- A new account gets the name of its login directory once: its own name, or
-- when a renamed account holds that, the name with -2, -3 and so on.
-- +goose StatementBegin
CREATE FUNCTION provider_accounts_login_name() RETURNS trigger AS $$
DECLARE
    candidate text := NEW.name;
    n integer := 1;
BEGIN
    IF NEW.login_name IS NULL THEN
        WHILE EXISTS (SELECT 1 FROM provider_accounts WHERE login_name = candidate) LOOP
            n := n + 1;
            candidate := left(NEW.name, 59 - length(n::text)) || '-' || n;
        END LOOP;
        NEW.login_name := candidate;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER provider_accounts_login_name BEFORE INSERT ON provider_accounts
    FOR EACH ROW EXECUTE FUNCTION provider_accounts_login_name();

-- +goose Down
DROP TRIGGER provider_accounts_login_name ON provider_accounts;
DROP FUNCTION provider_accounts_login_name();
ALTER TABLE provider_accounts DROP COLUMN login_name;
-- A capacity of a renamed account has a login that is not its name, which the
-- old check refused, so it is not validated.
ALTER TABLE runner_capacities ADD CONSTRAINT runner_capacities_check
    CHECK (login = '' OR login IS NOT DISTINCT FROM account) NOT VALID;
