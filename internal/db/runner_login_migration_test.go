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

// The hosts whose setup wrote logins, and still hold them, count as holding a login.
func TestRunnerLoginMigrationFindsTheHostsWithALogin(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 75); err != nil {
		t.Fatalf("migrate to 75: %v", err)
	}
	const wrote, failedBefore = `[{"key":"logins","state":"succeeded"},{"key":"runner-check","state":"failed"}]`, `[{"key":"logins","state":"skipped"}]`
	type op struct {
		kind, state, steps, at string
	}
	hosts := map[string]struct {
		ops  []op
		want bool
	}{
		"set-up":        {[]op{{"setup", "succeeded", wrote, "1"}}, true},
		"failed-later":  {[]op{{"setup", "failed", wrote, "1"}}, true},
		"failed-before": {[]op{{"setup", "failed", failedBefore, "1"}}, false},
		"removed":       {[]op{{"setup", "succeeded", wrote, "1"}, {"remove", "succeeded", "[]", "2"}}, false},
		"remove-failed": {[]op{{"setup", "succeeded", wrote, "1"}, {"remove", "failed", "[]", "2"}}, true},
		"set-up-again":  {[]op{{"remove", "succeeded", "[]", "1"}, {"setup", "succeeded", wrote, "2"}}, true},
		"only-checked":  {[]op{{"check", "succeeded", "[]", "1"}}, false},
	}
	for name, h := range hosts {
		if _, err := conn.ExecContext(t.Context(), `INSERT INTO hosts (name, address, login_user, public_key, private_key_ciphertext) VALUES ($1, 'example.com', 'root', 'k', '\x01')`, name); err != nil {
			t.Fatal(err)
		}
		for _, o := range h.ops {
			if _, err := conn.ExecContext(t.Context(), `INSERT INTO host_operations (host_id, kind, state, steps, started_at)
				SELECT id, $2, $3, $4::jsonb, timestamptz '2026-01-01' + ($5 || ' days')::interval FROM hosts WHERE name = $1`, name, o.kind, o.state, o.steps, o.at); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := provider.UpTo(t.Context(), 76); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	for name, h := range hosts {
		var has bool
		if err := conn.QueryRowContext(t.Context(), `SELECT login_version IS NOT NULL FROM hosts WHERE name = $1`, name).Scan(&has); err != nil || has != h.want {
			t.Errorf("%s: holds a login = %v (%v), want %v", name, has, err, h.want)
		}
	}
	if _, err := provider.DownTo(t.Context(), 75); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
}
