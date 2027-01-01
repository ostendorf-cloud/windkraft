// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestPushConfirmedCommitMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 20261228172239)
	execAll(t, conn, `INSERT INTO workflows (name) VALUES ('flow');
 INSERT INTO projects (name, repository_url, workflow_id)
 SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name='flow';
 INSERT INTO tasks (project_id,title,state,created_by,push_confirmed_run)
 SELECT id,'old','new','agent',uuidv7() FROM projects;`)
	for pass := 0; pass < 2; pass++ {
		upTo(t, provider, 20261229011454)
		var kept bool
		if err := conn.QueryRowContext(t.Context(), "SELECT push_confirmed_run IS NOT NULL AND push_confirmed_commit IS NULL FROM tasks WHERE title='old'").Scan(&kept); err != nil || !kept {
			t.Fatalf("legacy row: %v, %v", kept, err)
		}
		for _, value := range []string{strings.Repeat("0", 40), strings.Repeat("A", 64), strings.Repeat("f", 41), strings.Repeat("g", 40)} {
			if _, err := conn.ExecContext(t.Context(), "UPDATE tasks SET push_confirmed_commit=$1", value); err == nil {
				t.Fatalf("accepted %s", value)
			}
		}
		execAll(t, conn,
			"UPDATE tasks SET push_confirmed_commit=repeat('a',64)",
			"UPDATE tasks SET push_confirmed_commit=repeat('b',40)",
		)
		if pass == 0 {
			if _, err := provider.Down(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
}
