// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// The migration adds two tables, and going down drops them and nothing else.
func TestExternalUsageMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	const version, before = 20261225194339, 20261225182232
	upTo(t, provider, before)
	execAll(t, conn, `INSERT INTO users (id, github_id, github_login, name, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'octocat', 'Octo', '', now(), now())`)
	upTo(t, provider, version)
	execAll(t, conn, `INSERT INTO usage_reporters (user_id, name, account, token_hash) SELECT id, 'laptop', 'claude-a', sha256('a'::bytea) FROM users`)
	execAll(t, conn, `INSERT INTO external_requests (reporter_id, request_hash, session_hash, model, input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens, occurred_at)
		SELECT id, sha256('r'::bytea), sha256('s'::bytea), 'm', 1, 2, 3, 4, now() FROM usage_reporters`)
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	var tables, users int
	if err := conn.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM information_schema.tables WHERE table_name IN ('usage_reporters', 'external_requests')),
		(SELECT count(*) FROM users)`).Scan(&tables, &users); err != nil {
		t.Fatal(err)
	}
	if tables != 0 || users != 1 {
		t.Errorf("after down: %d tables, %d users", tables, users)
	}
	upTo(t, provider, version)
}
