// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestReleaseMovesMigration checks that moves and the publication of a release
// are stored after it, that a release noted before is checked again and that
// the migration goes down with both.
func TestReleaseMovesMigration(t *testing.T) {
	t.Parallel()
	const before, version = 20261224145352, 20261224181401
	ctx := t.Context()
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
		if _, err := conn.ExecContext(ctx, query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	count := func(table string) int {
		t.Helper()
		var n int
		if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := provider.UpTo(ctx, before); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	exec(`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"a"}]}')`)
	exec(`INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'w'`)
	exec(`INSERT INTO tasks (project_id, title, state, created_by, target_release)
		SELECT id, 'planned', 'backlog', 'agent', '1.0.0' FROM projects`)
	exec(`INSERT INTO orchestrator_release_marks (project_id, release, open_tasks, noted)
		SELECT id, '1.0.0', '', true FROM projects`)

	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatalf("migrate to the moves: %v", err)
	}
	if n := count("orchestrator_release_marks WHERE noted"); n != 0 {
		t.Errorf("%d releases still count as noted", n)
	}
	const move = `INSERT INTO task_release_moves (task_id, from_release, by_orchestrator, reason)
		SELECT id, '1.0.0', true, 'Too large.' FROM tasks`
	const wake = `INSERT INTO orchestrator_events (kind, dedupe, due_at) VALUES ('release_published', 'r', now())`
	exec(move)
	exec(wake)
	if _, err := conn.ExecContext(ctx, `INSERT INTO task_release_moves (task_id) SELECT id FROM tasks`); err == nil {
		t.Error("a move without an author was stored")
	}

	if _, err := provider.DownTo(ctx, before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if n := count("orchestrator_events"); n != 0 {
		t.Errorf("%d events after down", n)
	}
	if _, err := conn.ExecContext(ctx, wake); err == nil {
		t.Error("the old check took release_published")
	}
	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
	if n := count("task_release_moves"); n != 0 {
		t.Errorf("%d moves after down and up", n)
	}
}
