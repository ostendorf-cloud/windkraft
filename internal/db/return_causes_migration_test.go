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

// TestReturnCausesMigrationUpAndDown gives an existing counter row no new
// return and nothing reviewed, and takes the columns away again.
func TestReturnCausesMigrationUpAndDown(t *testing.T) {
	t.Parallel()
	const version, before = 20261225060803, 20261225031211
	conn, err := sql.Open("pgx", dbtest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	for _, q := range []string{
		`INSERT INTO workflows (name, document) VALUES ('flow', '{"name":"flow","steps":[{"key":"ci","type":"check"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'shop', 'https://github.com/example/shop', id FROM workflows`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 'old', 'new', 'agent' FROM projects`,
		`INSERT INTO task_step_counters (task_id, step_key, visits, conflict_returns) SELECT id, 'ci', 2, 1 FROM tasks`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	var visits, conflicts, outdated, unchanged int
	var open bool
	var commit, change sql.NullString
	if err := conn.QueryRowContext(t.Context(), `SELECT visits, conflict_returns, outdated_returns, unchanged_returns, return_open,
		reviewed_commit, reviewed_change FROM task_step_counters`).Scan(&visits, &conflicts, &outdated, &unchanged, &open, &commit, &change); err != nil {
		t.Fatal(err)
	}
	if visits != 2 || conflicts != 1 || outdated != 0 || unchanged != 0 || open || commit.Valid || change.Valid {
		t.Errorf("old row = %d visits, %d/%d/%d returns, open %v, reviewed %v %v", visits, conflicts, outdated, unchanged, open, commit, change)
	}
	if _, err := conn.ExecContext(t.Context(), `UPDATE task_step_counters SET reviewed_commit = 'main'`); err == nil {
		t.Error("a reviewed commit that is no commit ID was stored")
	}
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var columns int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'task_step_counters'
		AND column_name IN ('outdated_returns', 'unchanged_returns', 'return_open', 'reviewed_commit', 'reviewed_change')`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 0 {
		t.Errorf("%d columns stay after down", columns)
	}
}
