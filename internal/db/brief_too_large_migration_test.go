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

// The reason is allowed after the upgrade. The downgrade stops such a task.
func TestBriefTooLargeMigration(t *testing.T) {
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
	const version, before = 20261225005824, 20261224195351
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM projects`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const set = `UPDATE tasks SET state = 'needs_attention', attention_reason = 'brief_too_large'`
	if _, err := conn.ExecContext(t.Context(), set); err == nil {
		t.Fatal("the reason was allowed before the upgrade")
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(t.Context(), set); err != nil {
		t.Fatalf("after the upgrade: %v", err)
	}
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	var reason string
	if err := conn.QueryRowContext(t.Context(), `SELECT attention_reason FROM tasks`).Scan(&reason); err != nil || reason != "stopped" {
		t.Errorf("reason after the downgrade = %q, %v, want stopped", reason, err)
	}
	if _, err := conn.ExecContext(t.Context(), set); err == nil {
		t.Error("the reason is allowed after the downgrade")
	}
}
