// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// The runners of before stay visible: none of them is deleted.
func TestRunnerDeletedMigrationKeepsTheRunnersVisible(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	upTo(t, provider, 67)
	execAll(t, conn, `INSERT INTO runners (name, account, token_hash) VALUES ('r', 'work', sha256('r'::bytea))`)
	// Up to the last migration that still has a Down below it.
	upTo(t, provider, 69)
	var n int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM runners_public WHERE name = 'r'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("visible runners = %d, %v", n, err)
	}
	if _, err := provider.DownTo(t.Context(), 67); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
}
