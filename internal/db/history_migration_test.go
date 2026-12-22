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

// TestHistoryMigrationOpensAStayForEveryOpenTask migrates to the version before
// the history, seeds tasks in several states and checks the stays it opened.
func TestHistoryMigrationOpensAStayForEveryOpenTask(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 71); err != nil {
		t.Fatalf("migrate to 71: %v", err)
	}
	if _, err := conn.ExecContext(t.Context(), `
		INSERT INTO workflows (name, document) VALUES ('flow', '{"name": "flow", "steps": [{"key": "a", "name": "A", "type": "queue"}]}');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by)
		SELECT p.id, t.state, t.state, t.step_key, t.step_status, 'agent'
		FROM projects p, (VALUES ('new', NULL, NULL), ('active', 'build', 'running'), ('done', NULL, NULL), ('canceled', NULL, NULL))
		     AS t(state, step_key, step_status);`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := provider.UpTo(t.Context(), 72); err != nil {
		t.Fatalf("migrate to 72: %v", err)
	}
	var got string
	if err := conn.QueryRowContext(t.Context(), `
		SELECT string_agg(state || '/' || COALESCE(step_status, ''), ',' ORDER BY state) FROM task_stays WHERE ended_at IS NULL`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "active/running,new/"; got != want {
		t.Errorf("open stays = %q, want %q", got, want)
	}
}
