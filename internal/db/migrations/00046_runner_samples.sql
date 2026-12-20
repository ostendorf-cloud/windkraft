-- SPDX-License-Identifier: Elastic-2.0

-- +goose Up
-- One sample of the host of a runner, at most one a minute. The usage
-- retention deletes old samples together with the requests of runs.
CREATE TABLE runner_samples (
    runner_id          uuid        NOT NULL REFERENCES runners (id) ON DELETE CASCADE,
    sampled_at         timestamptz NOT NULL,
    cpu_percent        real        CHECK (cpu_percent BETWEEN 0 AND 100),
    memory_used_bytes  bigint      CHECK (memory_used_bytes >= 0),
    memory_total_bytes bigint      CHECK (memory_total_bytes >= 0),
    disk_used_bytes    bigint      CHECK (disk_used_bytes >= 0),
    disk_total_bytes   bigint      CHECK (disk_total_bytes >= 0),
    uptime_seconds     bigint      CHECK (uptime_seconds >= 0),
    PRIMARY KEY (runner_id, sampled_at)
);
CREATE INDEX runner_samples_sampled_at_idx ON runner_samples (sampled_at);
