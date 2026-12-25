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

func TestCheckChangedLinesMigration(t *testing.T) {
	t.Parallel()
	const before, version = 20261224234618, 20261225033815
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
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"merge"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM projects`,
		`INSERT INTO runners (name, token_hash) VALUES ('r', sha256('r'::bytea))`,
		`INSERT INTO checks (task_id, runner_id, step_key, action, state, timeout_seconds, outcome, finished_at)
		 SELECT t.id, r.id, 'merge', 'merge_pull_request', 'finished', 60, 'ok', now() FROM tasks t, runners r`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatal(err)
	}
	// A stored check holds none of the three values. A part of them is refused,
	// and so is a negative count.
	for name, set := range map[string]string{
		"url only":       `merged_pull_request_url = 'u'`,
		"counts only":    `lines_added = 1, lines_removed = 1`,
		"one count":      `merged_pull_request_url = 'u', lines_added = 1`,
		"negative count": `merged_pull_request_url = 'u', lines_added = 1, lines_removed = -1`,
	} {
		if _, err := conn.ExecContext(t.Context(), `UPDATE checks SET `+set); err == nil { //nolint:gosec // fixed texts of this test
			t.Errorf("%s was stored", name)
		}
	}
	if _, err := conn.ExecContext(t.Context(), `UPDATE checks SET merged_pull_request_url = 'u', lines_added = 0, lines_removed = 0`); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM checks`).Scan(&n); err != nil || n != 1 {
		t.Errorf("checks after down = %d, %v", n, err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
}
