// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestTokenLimitsMigration(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 20261229221913); err != nil {
		t.Fatalf("migrate to before token limits: %v", err)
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
		if _, err := provider.UpTo(t.Context(), 20261230004419); err != nil {
			t.Fatal(err)
		}
		var kept bool
		if err := conn.QueryRowContext(t.Context(), "SELECT push_confirmed_run IS NOT NULL AND limit_tokens IS NULL FROM tasks WHERE title='old'").Scan(&kept); err != nil || !kept {
			t.Fatalf("legacy row: %v, %v", kept, err)
		}
		for _, query := range []string{
			"UPDATE tasks SET limit_tokens=-1",
			"UPDATE settings SET command_output_chars=3999",
			"UPDATE settings SET run_warning_tokens=10, run_stop_tokens=10",
		} {
			if _, err := conn.ExecContext(t.Context(), query); err == nil {
				t.Fatalf("accepted %s", query)
			}
		}
		exec("UPDATE tasks SET limit_tokens=0")
		exec("UPDATE settings SET command_output_chars=4000, run_warning_tokens=10, run_stop_tokens=0")
		if pass == 0 {
			if _, err := provider.Down(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
}
