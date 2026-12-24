-- SPDX-License-Identifier: Elastic-2.0

-- Serializes the loading of the demo data, so two runs cannot both find an empty database.
-- name: LockDemoData :exec
SELECT pg_advisory_xact_lock(7002);

-- The tables the guard of `server demo-data` reads, and the tables its summary reports.
-- name: CountDemoData :one
SELECT
  (SELECT count(*) FROM projects) AS projects,
  (SELECT count(*) FROM tasks) AS tasks,
  (SELECT count(*) FROM runners) AS runners,
  (SELECT count(*) FROM hosts) AS hosts,
  (SELECT count(*) FROM initiatives) AS initiatives,
  (SELECT count(*) FROM provider_accounts) AS provider_accounts,
  (SELECT count(*) FROM api_tokens) AS api_tokens,
  (SELECT count(*) FROM usage_events) AS usage_events,
  (SELECT count(*) FROM notifications) AS notifications,
  (SELECT count(*) FROM users) AS users,
  (SELECT count(*) FROM sessions) AS sessions,
  (SELECT count(*) FROM runs) AS runs,
  (SELECT count(*) FROM comments) AS comments,
  (SELECT count(*) FROM human_requests) AS human_requests,
  (SELECT count(*) FROM checks) AS checks,
  (SELECT count(*) FROM host_operations) AS host_operations,
  (SELECT count(*) FROM orchestrator) AS orchestrator,
  (SELECT count(*) FROM orchestrator_authority) AS orchestrator_authority,
  (SELECT count(*) FROM orchestrator_log) AS orchestrator_log,
  (SELECT count(*) FROM task_holds) AS task_holds,
  (SELECT count(*) FROM task_release_moves) AS task_release_moves;
