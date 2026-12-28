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

func TestAPITokenAccessMigration(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 20261228172238); err != nil {
		t.Fatalf("migrate to before token access: %v", err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO users (id,github_id,github_login,avatar_url,created_at,updated_at) VALUES (gen_random_uuid(),1,'test','',now(),now())`)
	exec(`INSERT INTO api_tokens (id,user_id,name,token_hash,created_at,updated_at) SELECT gen_random_uuid(),id,'old',sha256('old'::bytea),now(),now() FROM users`)
	if _, err := provider.UpTo(t.Context(), 20261228172239); err != nil {
		t.Fatal(err)
	}
	var access string
	if err := conn.QueryRowContext(t.Context(), "SELECT access FROM api_tokens WHERE name='old'").Scan(&access); err != nil || access != "full" {
		t.Fatalf("access %q, %v", access, err)
	}
	exec(`INSERT INTO api_tokens (id,user_id,name,access,token_hash,created_at,updated_at) SELECT gen_random_uuid(),id,'limited','read',sha256('limited'::bytea),now(),now() FROM users`)
	if _, err := provider.Down(t.Context()); err != nil {
		t.Fatal(err)
	}
	var names string
	if err := conn.QueryRowContext(t.Context(), "SELECT string_agg(name, ',') FROM api_tokens").Scan(&names); err != nil || names != "old" {
		t.Fatalf("remaining %q, %v", names, err)
	}
}
