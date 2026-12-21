// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func (e *env) quotaOfAcc() (left *int, observed *time.Time) {
	e.t.Helper()
	err := e.pool.QueryRow(e.t.Context(), `SELECT quota_left_percent, quota_observed_at FROM provider_accounts WHERE name = 'acc'`).Scan(&left, &observed)
	if err != nil {
		e.t.Fatal(err)
	}
	return left, observed
}

func TestHeartbeatStoresTheQuotaOnTheAccountOfTheCapacity(t *testing.T) {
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

	if left, at := e.quotaOfAcc(); left != nil || at != nil {
		t.Fatalf("quota before any reading = %v, %v", left, at)
	}

	send := func(readings map[string]int) {
		c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat, QuotaLeftPercent: readings})
		recv(t, e.handled, "the heartbeat to be handled")
	}
	// A value outside 0 to 100, an unknown agent type and a type without capacity are dropped.
	send(map[string]int{"claude": 140, "nothing": 5, "codex": 50})
	if left, _ := e.quotaOfAcc(); left != nil {
		t.Fatalf("quota after bad readings = %v, want none", *left)
	}

	send(map[string]int{"claude": 37})
	left, at := e.quotaOfAcc()
	if left == nil || *left != 37 || at == nil || !at.Equal(e.clock.Now()) {
		t.Fatalf("quota = %v at %v, want 37 at %v", left, at, e.clock.Now())
	}

	// A heartbeat without a reading keeps the last one and its time: the scheduler
	// treats a reading older than six hours as unknown.
	e.clock.Advance(15 * time.Second)
	c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
	recv(t, e.handled, "the heartbeat to be handled")
	left2, at2 := e.quotaOfAcc()
	if left2 == nil || *left2 != 37 || !at2.Equal(*at) {
		t.Fatalf("quota after a heartbeat without a reading = %v at %v", left2, at2)
	}
}
