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

// The login of an account is new. Every capacity and session keeps the default login, and a runner may
// then hold a second account of a program.
func TestAccountLoginMigrationKeepsDataOnTheDefaultLogin(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 85); err != nil {
		t.Fatalf("migrate to 82: %v", err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, q := range []string{
		`INSERT INTO runners (name, token_hash) VALUES ('r', sha256('r'::bytea))`,
		`INSERT INTO provider_accounts (name, family) VALUES ('pro', 'openai'), ('max', 'openai')`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots, account) SELECT id, 'codex', 2, 'pro' FROM runners`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots) SELECT id, 'claude', 1 FROM runners`,
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"a"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows WHERE name = 'w'`,
		`INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 't', 'new', 'agent' FROM projects`,
		`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
			SELECT t.id, 'a', 'A', r.id, 'pro', 'codex', 'm' FROM tasks t, runners r`,
	} {
		exec(q)
	}
	if _, err := provider.UpTo(t.Context(), 86); err != nil {
		t.Fatalf("migrate to 86: %v", err)
	}
	var got string
	if err := conn.QueryRowContext(t.Context(), `SELECT concat_ws(' ',
		(SELECT string_agg(concat_ws(':', agent_type, slots, coalesce(account, '-'), '[' || login || ']'), ',' ORDER BY agent_type) FROM runner_capacities),
		(SELECT string_agg(concat_ws(':', account, '[' || login || ']'), ',') FROM sessions))`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "claude:1:-:[],codex:2:pro:[] pro:[]"; got != want {
		t.Errorf("after = %q, want %q", got, want)
	}

	exec(`INSERT INTO runner_capacities (runner_id, agent_type, slots, account, login) SELECT id, 'codex', 1, 'max', 'max' FROM runners`)
	// A second default login, and a login that is not the one of its account, are refused.
	for _, q := range []string{
		`INSERT INTO runner_capacities (runner_id, agent_type, slots, account, login) SELECT id, 'codex', 1, 'other', '' FROM runners`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots, account, login) SELECT id, 'opencode', 1, 'max', 'pro' FROM runners`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots) SELECT id, 'claude', 1 FROM runners`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}

	// Later an account can be renamed: its login directory keeps the first name.
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	exec(`UPDATE provider_accounts SET name = 'ultra' WHERE name = 'max'`)
	exec(`UPDATE runner_capacities SET account = 'ultra' WHERE account = 'max'`)
	exec(`INSERT INTO provider_accounts (name, family) VALUES ('max', 'openai')`)
	if err := conn.QueryRowContext(t.Context(),
		`SELECT string_agg(name || ':' || login_name, ',' ORDER BY name) FROM provider_accounts`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "max:max-2,pro:pro,ultra:max"; got != want {
		t.Errorf("login names = %q, want %q", got, want)
	}
}
