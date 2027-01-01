// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestRentalsMigration keeps the other notifications and the hosts up and down, and takes the messages
// about rentals away with the rentals.
func TestRentalsMigration(t *testing.T) {
	t.Parallel()
	const before, after = 20261231231442, 20270101162558
	conn := open(t, dbtest.New(t))
	provider := migrations(t, conn)
	count := func(query string) int {
		t.Helper()
		var n int
		if err := conn.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	refused := func(what, query string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), query); err == nil {
			t.Errorf("%s was accepted", what)
		}
	}
	upTo(t, provider, before)
	execAll(t, conn, `
		INSERT INTO hosts (id, name) VALUES (uuidv7(), 'burst');
		INSERT INTO notifications (kind, title) VALUES ('usage_review', '');`)
	upTo(t, provider, after)
	const rental = `INSERT INTO rentals (name, server_type, location, hours, priority, slots, host_id, price_hourly, price_monthly, currency)
		SELECT 'burst', 'cpx62', 'fsn1', 4, -10, '[]', id, 0.1, 62.1, 'EUR' FROM hosts;`
	execAll(t, conn, rental+`
		INSERT INTO notifications (kind, reason, title) VALUES ('rental', 'unsaved_work', 'burst');`)
	refused("a second live rental of one name", rental)
	refused("an ended rental without its time", `UPDATE rentals SET state = 'ended'`)
	refused("a rental of three days", `UPDATE rentals SET hours = 72`)
	refused("an unknown message", `INSERT INTO notifications (kind, reason, title) VALUES ('rental', 'lost', 'burst')`)
	execAll(t, conn, `UPDATE rentals SET state = 'ended', ended_at = now(); `+rental+` DELETE FROM hosts;`)
	if got := count(`SELECT count(*) FROM rentals WHERE host_id IS NULL`); got != 2 {
		t.Errorf("%d rentals outlive their host, want 2", got)
	}
	if _, err := provider.DownTo(t.Context(), before); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if got := count(`SELECT count(*) FROM notifications WHERE kind = 'usage_review'`); got != 1 {
		t.Errorf("other notifications = %d", got)
	}
	if got := count(`SELECT count(*) FROM notifications`); got != 1 {
		t.Errorf("notifications = %d", got)
	}
	upTo(t, provider, after)
	if got := count(`SELECT count(*) FROM rentals`); got != 0 {
		t.Errorf("rentals = %d", got)
	}
}
