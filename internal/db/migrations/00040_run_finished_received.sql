-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- When the engine took the finished frame of a run. The runner hub drops the
-- output of a run after that, and acknowledges a repeated frame at once.
ALTER TABLE runs ADD COLUMN finished_received_at timestamptz;
