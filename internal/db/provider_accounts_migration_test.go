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

// TestProviderAccountsMigrationBackfillsTheExistingRunners migrates to the version before
// the provider accounts, adds runners the way an old installation holds them, and checks
// what the migration made of them: one account per name with unknown billing, the family
// from the agent types, the account on each capacity and public projects, which every account serves.
func TestProviderAccountsMigrationBackfillsTheExistingRunners(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 50); err != nil {
		t.Fatalf("migrate to 50: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO runners (name, account, enabled, token_hash) SELECT n, a, true, sha256(n::bytea) FROM (VALUES ('a', 'work'), ('b', 'work'), ('c', 'mixed'), ('d', 'solo')) v(n, a)`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots) SELECT id, 'claude', 1 FROM runners WHERE name IN ('a', 'b')`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots) SELECT id, t, 1 FROM runners, unnest(ARRAY['claude', 'codex']) t WHERE name = 'c'`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots) SELECT id, 'codex', 2 FROM runners WHERE name = 'd'`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}

	want := map[string]string{"work": "anthropic", "mixed": "other", "solo": "openai"}
	rows, err := conn.QueryContext(t.Context(), `SELECT name, family, billing, reserve_percent, public_projects FROM provider_accounts`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[string]string{}
	for rows.Next() {
		var name, family, billing string
		var reserve int
		var public bool
		if err := rows.Scan(&name, &family, &billing, &reserve, &public); err != nil {
			t.Fatal(err)
		}
		got[name] = family
		if billing != "unknown" || reserve != 20 || !public {
			t.Errorf("account %s: billing %s, reserve %d, public %v; want unknown, 20, true", name, billing, reserve, public)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("accounts = %v, want %v", got, want)
	}
	for name, family := range want {
		if got[name] != family {
			t.Errorf("account %s has the family %q, want %q", name, got[name], family)
		}
	}

	var wrong int
	err = conn.QueryRowContext(t.Context(), `SELECT count(*) FROM runner_capacities c JOIN runners r ON r.id = c.runner_id WHERE c.account <> r.account`).Scan(&wrong)
	if err != nil || wrong != 0 {
		t.Errorf("capacities with another account than their runner: %d, %v", wrong, err)
	}
	var private int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM projects WHERE private`).Scan(&private); err != nil || private != 0 {
		t.Errorf("private projects after the migration: %d, %v", private, err)
	}
	// antigravity is a valid agent type now.
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO runner_capacities (runner_id, agent_type, slots, account) SELECT id, 'antigravity', 1, account FROM runners WHERE name = 'a'`); err != nil {
		t.Errorf("a capacity of antigravity: %v", err)
	}
}
