// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

func TestDropHostSSHColumnsMigration(t *testing.T) {
	t.Parallel()
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	const version = 20261231231442
	if _, err := provider.UpTo(t.Context(), version-1); err != nil {
		t.Fatal(err)
	}
	execAll(t, conn,
		`INSERT INTO runners (name, token_hash) VALUES ('runner', sha256('runner'::bytea))`,
		`INSERT INTO hosts (name, runner_id) SELECT 'build', id FROM runners WHERE name = 'runner'`,
		`INSERT INTO host_operations (host_id, kind, state, ended_at)
		 SELECT id, 'check', 'succeeded', now() FROM hosts`,
		`INSERT INTO host_operations (host_id, kind) SELECT id, 'update' FROM hosts`,
	)

	text := func(query string) string {
		t.Helper()
		var value string
		if err := conn.QueryRowContext(t.Context(), query).Scan(&value); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return value
	}
	const data = `SELECT jsonb_build_array(h.id, h.name, h.runner_id,
		(SELECT jsonb_agg(o ORDER BY o.write_order) FROM host_operations o WHERE o.host_id = h.id))
		FROM hosts h WHERE h.name = 'build'`
	const schema = `SELECT jsonb_build_array(
		(SELECT jsonb_object_agg(column_name, jsonb_build_array(data_type, is_nullable, column_default))
		 FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'hosts'),
		(SELECT jsonb_object_agg(conname, pg_get_constraintdef(oid))
		 FROM pg_constraint WHERE conrelid = 'hosts'::regclass AND contype = 'c'))`
	rows, definitions := text(data), text(schema)
	checkRows := func() {
		t.Helper()
		if got := text(data); got != rows {
			t.Fatalf("host and operations = %s, want %s", got, rows)
		}
	}
	up := func() {
		t.Helper()
		if _, err := provider.UpTo(t.Context(), version); err != nil {
			t.Fatal(err)
		}
		checkRows()
		const remaining = `SELECT COALESCE(string_agg(name, ', '), '') FROM (
			SELECT attname AS name FROM pg_attribute WHERE attrelid = 'hosts'::regclass AND NOT attisdropped
			AND attname IN ('connection', 'address', 'port', 'login_user', 'public_key',
				'private_key_ciphertext', 'key_version', 'host_key', 'pending_host_key')
			UNION ALL
			SELECT conname FROM pg_constraint WHERE conrelid = 'hosts'::regclass
			AND conname IN ('hosts_connection_check', 'hosts_connection_data')
		) obsolete`
		if got := text(remaining); got != "" {
			t.Fatalf("obsolete columns or constraints remain on hosts: %s", got)
		}
	}
	up()
	if _, err := provider.Down(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkRows()
	if got := text(schema); got != definitions {
		t.Fatalf("restored hosts schema = %s, want %s", got, definitions)
	}
	execAll(t, conn, `INSERT INTO hosts (name) VALUES ('new')`)
	if got := text(`SELECT string_agg(name, ',' ORDER BY name) FROM hosts
		WHERE connection = 'command' AND num_nonnulls(address, port, login_user, public_key,
			private_key_ciphertext, key_version, host_key, pending_host_key) = 0`); got != "build,new" {
		t.Fatalf("command hosts without SSH data = %q, want build,new", got)
	}
	for constraint, query := range map[string]string{
		"hosts_connection_check": `INSERT INTO hosts (name, connection, address, port, login_user,
			public_key, private_key_ciphertext, key_version) VALUES ('old', 'ssh', 'example.org', 22, 'root', 'key', '\x01', 1)`,
		"hosts_connection_data": `UPDATE hosts SET address = 'example.org' WHERE name = 'build'`,
	} {
		_, err := conn.ExecContext(t.Context(), query)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != constraint {
			t.Fatalf("want violation of %s, got %v", constraint, err)
		}
	}
	up()
}
