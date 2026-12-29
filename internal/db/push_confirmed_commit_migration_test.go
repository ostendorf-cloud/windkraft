// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestPushConfirmedCommitMigration(t *testing.T) {
	t.Parallel()
	conn, err := sql.Open("pgx", dbtest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 20261228172239); err != nil {
		t.Fatalf("migrate to before push confirmation: %v", err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO workflows (name) VALUES ('flow');
 INSERT INTO projects (name, repository_url, workflow_id)
 SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name='flow';
 INSERT INTO tasks (project_id,title,state,created_by,push_confirmed_run)
 SELECT id,'old','new','agent',uuidv7() FROM projects;`)
	for pass := 0; pass < 2; pass++ {
		if _, err := provider.UpTo(t.Context(), 20261229011454); err != nil {
			t.Fatal(err)
		}
		var kept bool
		if err := conn.QueryRowContext(t.Context(), "SELECT push_confirmed_run IS NOT NULL AND push_confirmed_commit IS NULL FROM tasks WHERE title='old'").Scan(&kept); err != nil || !kept {
			t.Fatalf("legacy row: %v, %v", kept, err)
		}
		for _, value := range []string{strings.Repeat("0", 40), strings.Repeat("A", 64), strings.Repeat("f", 41), strings.Repeat("g", 40)} {
			if _, err := conn.ExecContext(t.Context(), "UPDATE tasks SET push_confirmed_commit=$1", value); err == nil {
				t.Fatalf("accepted %s", value)
			}
		}
		exec("UPDATE tasks SET push_confirmed_commit=repeat('a',64)")
		exec("UPDATE tasks SET push_confirmed_commit=repeat('b',40)")
		if pass == 0 {
			if _, err := provider.Down(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
}
