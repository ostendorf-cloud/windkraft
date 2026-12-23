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

// An operation of a host from before the upgrade has no place in the write
// order. New operations get rising numbers.
func TestHostOperationOrderMigration(t *testing.T) {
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
	const before, version = 105, 20261223174602
	if _, err := provider.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// Each operation has ended, as a host has one running operation at most.
	const operation = `INSERT INTO host_operations (host_id, kind, state, ended_at)
		SELECT id, 'check', 'succeeded', now() FROM hosts`
	exec(`INSERT INTO hosts (name, connection, port, key_version) VALUES ('h', 'command', NULL, NULL)`)
	exec(operation)

	up := func() {
		t.Helper()
		if _, err := provider.UpTo(t.Context(), version); err != nil {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	up()
	var old int64
	if err := conn.QueryRowContext(t.Context(), `SELECT write_order FROM host_operations`).Scan(&old); err != nil || old != 0 {
		t.Fatalf("write_order of the old operation = %d, %v", old, err)
	}

	var last int64
	for range 2 {
		var n int64
		if err := conn.QueryRowContext(t.Context(), operation+` RETURNING write_order`).Scan(&n); err != nil {
			t.Fatalf("%s: %v", operation, err)
		}
		if n <= last {
			t.Errorf("write_order %d after %d", n, last)
		}
		last = n
	}

	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	up()
}
