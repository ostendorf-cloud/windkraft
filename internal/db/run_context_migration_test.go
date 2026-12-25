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

// TestRunContextMigration keeps a stored run up and down, and reads an old run
// as unknown.
func TestRunContextMigration(t *testing.T) {
	t.Parallel()
	const before, after = 20261225050143, 20261225074744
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
			t.Fatalf("exec: %v", err)
		}
	}
	one := func(query string) bool {
		t.Helper()
		var ok bool
		if err := conn.QueryRowContext(t.Context(), query).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec(`
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by)
		SELECT id, 't', 'active', 'build', 'waiting', 'agent' FROM projects;
		INSERT INTO runners (name, token_hash) VALUES ('r1', sha256('r1'));
		INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_type, model, ended)
		SELECT t.id, 'build', 'Build', r.id, 'claude', 'opus', true FROM tasks t, runners r;
		INSERT INTO runs (session_id, attempt, state, ended_at) SELECT id, 1, 'succeeded', now() FROM sessions;`)
	if _, err := provider.UpTo(t.Context(), after); err != nil {
		t.Fatalf("migrate to %d: %v", after, err)
	}
	if !one(`SELECT brief_bytes IS NULL AND plugins IS NULL AND skills IS NULL FROM runs`) {
		t.Error("an old run is not unknown")
	}
	exec(`UPDATE runs SET brief_bytes = 1, plugins = '[]', skills = '{a}'`)
	for name, query := range map[string]string{
		"negative size": `UPDATE runs SET brief_bytes = -1`,
		"no array":      `UPDATE runs SET plugins = '{}'`,
	} {
		if _, err := conn.ExecContext(t.Context(), query); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if !one(`SELECT count(*) = 1 FROM runs`) {
		t.Error("the run is gone")
	}
	if _, err := provider.UpTo(t.Context(), after); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
