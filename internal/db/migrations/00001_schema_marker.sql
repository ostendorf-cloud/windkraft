-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- goose needs at least one migration. This one only marks the schema as
-- owned by windkraft. The first tables come with the first feature.
COMMENT ON SCHEMA public IS 'windkraft';
