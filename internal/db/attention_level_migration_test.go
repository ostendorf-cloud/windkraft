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

// TestAttentionLevelMigration gives what waits already the level it was pushed
// with, up and down.
func TestAttentionLevelMigration(t *testing.T) {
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
	exec := func(query string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	const before, version = 20261224005655, 20261224021819
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec(`
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, step_key, step_status, attention_reason, created_by)
		SELECT id, v.title, v.state, 'plan', v.status, v.reason, 'agent' FROM projects,
		(VALUES ('a', 'needs_attention', NULL, 'run_failed'), ('b', 'active', 'waiting_for_person', NULL),
			('c', 'active', 'waiting', NULL), ('d', 'done', NULL, NULL)) v(title, state, status, reason);`)
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	var got string
	if err := conn.QueryRowContext(t.Context(), `SELECT string_agg(COALESCE(attention_level, '-'), ',' ORDER BY title) FROM tasks`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "important,important,-,-"; got != want {
		t.Errorf("levels = %q, want %q", got, want)
	}
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	exec(`UPDATE tasks SET title = title`)
}
