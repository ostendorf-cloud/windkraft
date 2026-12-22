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

// The runners of before stay visible: none of them is deleted.
func TestRunnerDeletedMigrationKeepsTheRunnersVisible(t *testing.T) {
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
	if _, err := provider.UpTo(t.Context(), 67); err != nil {
		t.Fatalf("migrate to 67: %v", err)
	}
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO runners (name, account, token_hash) VALUES ('r', 'work', sha256('r'::bytea))`); err != nil {
		t.Fatal(err)
	}
	// Up to the last migration that still has a Down below it.
	if _, err := provider.UpTo(t.Context(), 69); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	var n int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM runners_public WHERE name = 'r'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("visible runners = %d, %v", n, err)
	}
	if _, err := provider.DownTo(t.Context(), 67); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
}
