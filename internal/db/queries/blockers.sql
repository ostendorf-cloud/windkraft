-- SPDX-License-Identifier: Elastic-2.0

-- The capacities that could start a run: runners that take work and are not deleted, more than 0 slots,
-- with what can keep their runner from starting one.
-- name: ListBlockerCapacities :many
SELECT r.id AS runner_id, r.name AS runner_name, r.version, r.not_ready_cause, r.not_ready_reason,
       r.not_ready_since, r.outdated_since,
       r.disconnected_since, c.agent_type, c.account
FROM runners r
JOIN runner_capacities c ON c.runner_id = r.id AND c.slots > 0
WHERE r.takes_work AND r.deleted_at IS NULL
ORDER BY r.name, r.id, c.agent_type;
