// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestPriorityGroupsMigrationUpAndDown puts the projects that exist into no
// group, so that every one counts as in group 1, and goes back and up again.
func TestPriorityGroupsMigrationUpAndDown(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 94)
	execAll(t, conn,
		`INSERT INTO workflows (name, document) VALUES ('flow', '{"name":"flow","steps":[{"key":"ready","type":"queue"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id)
		 SELECT p.name, 'https://github.com/example/' || p.name, w.id FROM workflows w, (VALUES ('shop'), ('lib')) p(name)`,
	)
	numbers := func(when string) {
		t.Helper()
		var n int
		if err := conn.QueryRowContext(t.Context(),
			`SELECT count(*) FROM project_group_numbers WHERE group_number = 1 AND group_name IS NULL AND NOT has_groups`).Scan(&n); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if n != 2 {
			t.Errorf("%s: %d projects in group 1, want 2", when, n)
		}
	}
	upTo(t, provider, 95)
	numbers("after up")
	if _, err := provider.DownTo(t.Context(), 94); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	upTo(t, provider, 95)
	numbers("after down and up")
}
