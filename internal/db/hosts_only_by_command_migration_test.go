// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"database/sql"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// The upgrade refuses a host that still uses SSH and changes nothing, so the version before can
// start again.
func TestHostsOnlyByCommandMigration(t *testing.T) {
	t.Parallel()
	conn, err := sql.Open("pgx", dbtest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	const before, version = 20261224234618, 20261225014908
	all := os.DirFS("migrations")
	// The migrations of the version before.
	earlier := fstest.MapFS{}
	names, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		v, err := goose.NumericComponent(name)
		if err != nil {
			t.Fatal(err)
		}
		if v > before {
			continue
		}
		data, err := fs.ReadFile(all, name)
		if err != nil {
			t.Fatal(err)
		}
		earlier[name] = &fstest.MapFile{Data: data}
	}
	provider := func(files fs.FS) *goose.Provider {
		t.Helper()
		p, err := goose.NewProvider(goose.DialectPostgres, conn, files)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	old, newest := provider(earlier), provider(all)
	if _, err := old.UpTo(t.Context(), before); err != nil {
		t.Fatalf("migrate to %d: %v", before, err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	text := func(q string) string {
		t.Helper()
		var s string
		if err := conn.QueryRowContext(t.Context(), q).Scan(&s); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return s
	}
	const sshHost = `INSERT INTO hosts (name, address, login_user, public_key, private_key_ciphertext) VALUES ($1, 'a.example.com', 'root', 'ssh-ed25519 AAAA windkraft', '\x01')`
	for _, name := range []string{"build", "100% %s"} {
		if _, err := conn.ExecContext(t.Context(), sshHost, name); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO hosts (name, connection, port, key_version) VALUES ('by-command', 'command', NULL, NULL)`)
	for _, kind := range []string{"check", "move"} {
		exec(`INSERT INTO host_operations (host_id, kind, state, ended_at) SELECT id, '` + kind + `', 'succeeded', now() FROM hosts WHERE name = 'by-command'`)
	}
	const everything = `SELECT (SELECT jsonb_agg(to_jsonb(h) ORDER BY h.name) FROM hosts h)::text || (SELECT jsonb_agg(to_jsonb(o) ORDER BY o.id) FROM host_operations o)::text`
	rows := text(everything)

	_, err = newest.UpTo(t.Context(), version)
	if err == nil || !strings.Contains(err.Error(), "these hosts still use SSH, which this version no longer supports: 100% %s, build. They were not changed") || strings.Contains(err.Error(), "by-command") {
		t.Fatalf("migrate with SSH hosts = %v", err)
	}
	if got := text(everything); got != rows {
		t.Errorf("rows changed:\n%s\n%s", rows, got)
	}
	// Going back: the version before starts on the database.
	if _, err := provider(earlier).Up(t.Context()); err != nil {
		t.Fatalf("the version before cannot migrate: %v", err)
	}

	// The person moves the hosts to their command.
	exec(`UPDATE hosts SET connection = 'command', address = NULL, port = NULL, login_user = NULL, public_key = NULL, private_key_ciphertext = NULL, key_version = NULL`)
	if _, err := newest.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if got := text(`SELECT string_agg(kind, ',' ORDER BY kind) FROM host_operations`); got != "check" {
		t.Errorf("operations = %s", got)
	}
	if _, err := conn.ExecContext(t.Context(), sshHost, "again"); err == nil {
		t.Error("a host that uses SSH was taken")
	}
	exec(`INSERT INTO hosts (name) VALUES ('new')`)
	if got := text(`SELECT concat_ws(' ', connection, port, key_version) FROM hosts WHERE name = 'new'`); got != "command" {
		t.Errorf("a new host = %q", got)
	}

	if _, err := newest.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if _, err := newest.UpTo(t.Context(), version); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
