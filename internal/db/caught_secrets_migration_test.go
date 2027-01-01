// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestCaughtSecretsMigration migrates up and down and holds the rules of the table.
func TestCaughtSecretsMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 96)
	refused := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err == nil {
			t.Errorf("accepted: %q", q)
		}
	}
	execAll(t, conn,
		`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'u', 'https://example.com/a.png', now(), now())`,
		`INSERT INTO runners (name, enabled, token_hash) VALUES ('r', true, sha256('r'::bytea))`,
		`INSERT INTO initiatives (title, idea, state, created_by_user_id) SELECT 'c', 'i', 'asking', id FROM users`,
	)
	execAll(t, conn, `INSERT INTO sessions (initiative_id, step_key, step_name, runner_id, account, agent_type, model)
		SELECT i.id, 'refine', 'Refine', r.id, 'p', 'claude', 'm' FROM initiatives i, runners r`)
	execAll(t, conn, `INSERT INTO runs (session_id, attempt, state) SELECT id, 1, 'running' FROM sessions`)

	insert := func(source string) string {
		return `INSERT INTO caught_secrets (source, runner_id, run_id, caught_at) SELECT '` + source + `', r.id, u.id, now() FROM runners r, runs u`
	}
	const closeIt = `UPDATE caught_secrets SET closed_at = now(), closed_by_user_id = (SELECT id FROM users), resolution = `
	refused(insert("run_token"))
	execAll(t, conn, insert("github_login"))
	refused(insert("github_login"))
	refused(`UPDATE caught_secrets SET closed_at = now()`)
	refused(`UPDATE caught_secrets SET resolution = 'replaced'`)
	refused(closeIt + `'not_a_login'`)
	refused(closeIt + `'ignored'`)
	execAll(t, conn, closeIt+`'replaced'`)
	// A closed item does not hold back the next one.
	execAll(t, conn,
		insert("github_login"),
		insert("pattern"),
		closeIt+`'not_a_login' WHERE source = 'pattern'`,
	)

	if _, err := provider.DownTo(t.Context(), 95); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	refused(`SELECT 1 FROM caught_secrets`)
}
