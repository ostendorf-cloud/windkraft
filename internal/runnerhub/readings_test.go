// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// A reading of the quota is written when the value changes, and a value that
// holds only moves its end.
func TestHeartbeatRecordsTheQuotaWhenItChanges(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	for _, q := range []string{
		`INSERT INTO provider_accounts (name, family) VALUES ('acc', 'anthropic')`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots, account) SELECT id, 'claude', 1, 'acc' FROM runners WHERE name = 'r1'`,
	} {
		if _, err := e.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	start := e.clock.Now()
	reset := start.Add(2 * time.Hour)
	send := func(l wire.Limit) {
		c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat, Limits: map[string][]wire.Limit{"claude": {l}}})
		recv(t, e.handled, "the heartbeat to be handled")
	}
	// Each reading as the percent left and the seconds it was first and last seen.
	want := func(step string, rows ...string) {
		t.Helper()
		got, err := e.pool.Query(ctx, `SELECT left_percent, first_observed_at, last_observed_at FROM provider_limit_readings ORDER BY first_observed_at, id`)
		if err != nil {
			t.Fatal(err)
		}
		defer got.Close()
		var out []string
		for got.Next() {
			var left int
			var first, last time.Time
			if err := got.Scan(&left, &first, &last); err != nil {
				t.Fatal(err)
			}
			seconds := func(at time.Time) string { return strconv.Itoa(int(at.Sub(start).Round(time.Second).Seconds())) }
			out = append(out, strconv.Itoa(left)+" "+seconds(first)+"-"+seconds(last))
		}
		if !slices.Equal(out, rows) {
			t.Errorf("%s: readings = %q, want %q", step, out, rows)
		}
	}
	five := func(left int, resets time.Time) wire.Limit {
		return wire.Limit{Window: "five_hour", LeftPercent: ptr(left), ResetsAt: &resets}
	}

	send(five(60, reset))
	want("first", "60 0-0")
	e.clock.Advance(15 * time.Second)
	send(five(60, reset.Add(time.Minute)))
	want("same value", "60 0-15")
	e.clock.Advance(15 * time.Second)
	send(five(58, reset))
	want("new value", "60 0-15", "58 30-30")
	e.clock.Advance(15 * time.Second)
	send(five(58, reset.Add(time.Hour)))
	want("reset time moved", "60 0-15", "58 30-30", "58 45-45")
	e.clock.Advance(15 * time.Second)
	send(wire.Limit{Window: "five_hour", Unavailable: wire.LimitNotReported})
	want("no value", "60 0-15", "58 30-30", "58 45-45")
	// After a long silence the same value starts a new row: the gap was not observed.
	// The clock stays, so the connection does: the last reading is moved into the past instead.
	if _, err := e.pool.Exec(ctx, `UPDATE provider_limit_readings
		SET first_observed_at = first_observed_at - interval '1 day', last_observed_at = last_observed_at - interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(15 * time.Second)
	send(five(58, reset.Add(time.Hour)))
	want("after a gap", "60 -86400--86385", "58 -86370--86370", "58 -86355--86355", "58 75-75")
}
