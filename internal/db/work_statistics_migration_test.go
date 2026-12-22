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

// TestWorkStatisticsMigration migrates to the version before the statistics,
// seeds a task and a result, and checks what the new columns take, and that
// Down removes them again.
func TestWorkStatisticsMigration(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 92); err != nil {
		t.Fatalf("migrate to 92: %v", err)
	}
	exec := func(query string) error {
		_, err := conn.ExecContext(t.Context(), query)
		return err
	}
	for _, q := range []string{
		`INSERT INTO workflows (name) VALUES ('flow')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow'`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'canceled', 'agent' FROM projects`,
		`INSERT INTO comments (task_id, kind, step_key, outcome, body) SELECT id, 'result', 'a', 'o', 'b' FROM tasks`,
		`INSERT INTO comments (task_id, kind, body) SELECT id, 'system', 'b' FROM tasks`,
		// A task closed as a duplicate before the migration.
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 'original', 'canceled', 'agent' FROM projects`,
		`INSERT INTO task_reports (task_id, reporter_id, duplicate) SELECT o.id, r.id, true FROM tasks o, tasks r WHERE o.title = 'original' AND r.title = 't'`,
	} {
		if err := exec(q); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
	}
	if _, err := provider.UpTo(t.Context(), 94); err != nil {
		t.Fatalf("migrate to 94: %v", err)
	}
	var recorded string
	if err := conn.QueryRowContext(t.Context(),
		`SELECT string_agg(title || ' ' || COALESCE(cancel_reason, '-'), ', ' ORDER BY title) FROM tasks`).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if want := "original -, t duplicate"; recorded != want {
		t.Errorf("reasons after the migration = %q, want %q", recorded, want)
	}
	// In this order: the last one needs a canceled task with a reason.
	for _, tc := range []struct {
		query string
		ok    bool
	}{
		{`UPDATE comments SET return_reason = 'finding' WHERE kind = 'result'`, true},
		{`UPDATE comments SET return_reason = 'conflict' WHERE kind = 'result'`, true},
		{`UPDATE comments SET return_reason = 'other' WHERE kind = 'result'`, false},
		{`UPDATE comments SET return_reason = 'finding' WHERE kind = 'system'`, false},
		{`UPDATE tasks SET cancel_reason = 'duplicate'`, true},
		{`UPDATE tasks SET cancel_reason = 'not_wanted'`, true},
		{`UPDATE tasks SET cancel_reason = 'other'`, false},
		{`UPDATE tasks SET state = 'new'`, false},
	} {
		if err := exec(tc.query); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.query, err)
		}
	}
	if _, err := provider.DownTo(t.Context(), 92); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	for _, query := range []string{`SELECT return_reason FROM comments`, `SELECT cancel_reason FROM tasks`} {
		if err := exec(query); err == nil {
			t.Errorf("%s works after Down", query)
		}
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
