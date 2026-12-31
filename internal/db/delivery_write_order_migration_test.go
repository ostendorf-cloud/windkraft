// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// A delivery from before the upgrade has no place in the write order. New
// deliveries get rising numbers.
func TestDeliveryWriteOrderMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 101)
	// Each call makes one more notification of the task and its delivery.
	const notification = `INSERT INTO notifications (kind, task_id, project_id, task_number, title, audience)
		SELECT 'done', id, project_id, number, title, 'owner' FROM tasks RETURNING id`
	const delivery = `WITH n AS (` + notification + `)
		INSERT INTO notification_deliveries (notification_id, user_id, channel, next_attempt_at)
		SELECT n.id, users.id, 'webhook', now() FROM n, users`
	execAll(t, conn, `INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
		VALUES (uuidv7(), 1, 'u', 'https://example.com/a.png', now(), now())`)
	execAll(t, conn,
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM projects`,
		delivery,
	)

	upTo(t, provider, 104)
	var old int64
	if err := conn.QueryRowContext(t.Context(), `SELECT write_order FROM notification_deliveries`).Scan(&old); err != nil || old != 0 {
		t.Fatalf("write_order of the old delivery = %d, %v", old, err)
	}

	var last int64
	for range 3 {
		var n int64
		if err := conn.QueryRowContext(t.Context(), delivery+` RETURNING write_order`).Scan(&n); err != nil {
			t.Fatalf("%s: %v", delivery, err)
		}
		if n <= last {
			t.Errorf("write_order %d after %d", n, last)
		}
		last = n
	}

	if _, err := provider.DownTo(t.Context(), 101); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	upTo(t, provider, 104)
}
