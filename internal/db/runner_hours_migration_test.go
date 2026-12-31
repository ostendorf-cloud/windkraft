// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestRunnerHoursMigration migrates over an enabled and a paused runner and back.
func TestRunnerHoursMigration(t *testing.T) {
	t.Parallel()
	const version = 20261225074429
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	// Everything before this migration.
	var before int64
	for _, s := range provider.ListSources() {
		if s.Version < version && s.Version > before {
			before = s.Version
		}
	}
	upTo(t, provider, before)
	takes := func(name string, want bool) {
		t.Helper()
		var got bool
		if err := conn.QueryRowContext(t.Context(), `SELECT takes_work FROM runners_public WHERE name = $1`, name).Scan(&got); err != nil || got != want {
			t.Errorf("takes_work of %s = %v, %v, want %v", name, got, err, want)
		}
	}
	execAll(t, conn, `INSERT INTO runners (name, enabled, token_hash) VALUES ('on', true, sha256('on'::bytea)), ('off', false, sha256('off'::bytea))`)

	upTo(t, provider, version)
	takes("on", true)
	takes("off", false)
	execAll(t, conn, `UPDATE runners SET outside_hours_until = now() + interval '1 hour'`)
	takes("on", false)
	takes("off", false)

	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	for _, query := range []string{
		`SELECT hours FROM runners`,
		`SELECT outside_hours_until FROM runners`,
		`SELECT takes_work FROM runners`,
	} {
		if _, err := conn.ExecContext(t.Context(), query); err == nil {
			t.Errorf("%q still works after down", query)
		}
	}
	execAll(t, conn,
		`SELECT * FROM runners_public`,
		`SELECT * FROM waiting_tasks`,
	)
}
