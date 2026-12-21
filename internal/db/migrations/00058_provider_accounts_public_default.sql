-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- A provider account serves public projects by default. The field has not shipped in a release
-- (v0.5.0 predates it), so turning on every existing row overrides no choice of a running installation.
ALTER TABLE provider_accounts ALTER COLUMN public_projects SET DEFAULT true;
UPDATE provider_accounts SET public_projects = true;
