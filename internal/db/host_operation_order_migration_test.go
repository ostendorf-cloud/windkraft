// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// An operation of a host from before the upgrade has no place in the write
// order. New operations get rising numbers.
func TestHostOperationOrderMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	const before, version = 105, 20261223174602
	upTo(t, provider, before)
	// Each operation has ended, as a host has one running operation at most.
	const operation = `INSERT INTO host_operations (host_id, kind, state, ended_at)
		SELECT id, 'check', 'succeeded', now() FROM hosts`
	execAll(t, conn,
		`INSERT INTO hosts (name, connection, port, key_version) VALUES ('h', 'command', NULL, NULL)`,
		operation,
	)

	upTo(t, provider, version)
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
	upTo(t, provider, version)
}
