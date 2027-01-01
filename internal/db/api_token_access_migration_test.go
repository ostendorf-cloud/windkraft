// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestAPITokenAccessMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 20261228172238)
	execAll(t, conn,
		`INSERT INTO users (id,github_id,github_login,avatar_url,created_at,updated_at) VALUES (gen_random_uuid(),1,'test','',now(),now())`,
		`INSERT INTO api_tokens (id,user_id,name,token_hash,created_at,updated_at) SELECT gen_random_uuid(),id,'old',sha256('old'::bytea),now(),now() FROM users`,
	)
	upTo(t, provider, 20261228172239)
	var access string
	if err := conn.QueryRowContext(t.Context(), "SELECT access FROM api_tokens WHERE name='old'").Scan(&access); err != nil || access != "full" {
		t.Fatalf("access %q, %v", access, err)
	}
	execAll(t, conn, `INSERT INTO api_tokens (id,user_id,name,access,token_hash,created_at,updated_at) SELECT gen_random_uuid(),id,'limited','read',sha256('limited'::bytea),now(),now() FROM users`)
	if _, err := provider.Down(t.Context()); err != nil {
		t.Fatal(err)
	}
	var names string
	if err := conn.QueryRowContext(t.Context(), "SELECT string_agg(name, ',') FROM api_tokens").Scan(&names); err != nil || names != "old" {
		t.Fatalf("remaining %q, %v", names, err)
	}
}
