// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestRunContextMigration keeps a stored run up and down, and reads an old run
// as unknown.
func TestRunContextMigration(t *testing.T) {
	t.Parallel()
	const before, after = 20261225105226, 20261225131242
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	one := func(query string) bool {
		t.Helper()
		var ok bool
		if err := conn.QueryRowContext(t.Context(), query).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	upTo(t, provider, before)
	execAll(t, conn, `
		INSERT INTO workflows (name) VALUES ('flow');
		INSERT INTO projects (name, repository_url, workflow_id)
		SELECT 'shop', 'https://github.com/example/shop', id FROM workflows WHERE name = 'flow';
		INSERT INTO tasks (project_id, title, state, step_key, step_status, created_by)
		SELECT id, 't', 'active', 'build', 'waiting', 'agent' FROM projects;
		INSERT INTO runners (name, token_hash) VALUES ('r1', sha256('r1'));
		INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_type, model, ended)
		SELECT t.id, 'build', 'Build', r.id, 'claude', 'opus', true FROM tasks t, runners r;
		INSERT INTO runs (session_id, attempt, state, ended_at) SELECT id, 1, 'succeeded', now() FROM sessions;`)
	upTo(t, provider, after)
	if !one(`SELECT brief_bytes IS NULL AND plugins IS NULL AND skills IS NULL FROM runs`) {
		t.Error("an old run is not unknown")
	}
	execAll(t, conn, `UPDATE runs SET brief_bytes = 1, plugins = '[]', skills = '{a}'`)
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
	upTo(t, provider, after)
}
