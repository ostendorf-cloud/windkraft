-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- When the server sent the check to its runner. A pending check without it
-- is sent at the next tick of the scheduler, and again after a reconnect when
-- the runner does not list it.
ALTER TABLE checks ADD COLUMN sent_at timestamptz;
