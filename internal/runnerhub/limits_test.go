// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// storedLimit is a row of provider_account_limits as a test reads it.
type storedLimit struct {
	window      string
	left        *int
	resetsAt    *time.Time
	observedAt  time.Time
	unavailable *string
}

func (e *env) limitsOfAcc() map[string]storedLimit {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `
		SELECT l."window", l.left_percent, l.resets_at, l.observed_at, l.unavailable
		FROM provider_account_limits l JOIN provider_accounts a ON a.id = l.account_id WHERE a.name = 'acc'`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]storedLimit{}
	for rows.Next() {
		var l storedLimit
		if err := rows.Scan(&l.window, &l.left, &l.resetsAt, &l.observedAt, &l.unavailable); err != nil {
			e.t.Fatal(err)
		}
		out[l.window] = l
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func ptr[T any](v T) *T { return &v }

func TestHeartbeatStoresSeveralLimitsOnTheAccountOfTheCapacity(t *testing.T) {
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

	if got := e.limitsOfAcc(); len(got) != 0 {
		t.Fatalf("limits before any reading = %v", got)
	}
	send := func(limits map[string][]wire.Limit) {
		c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat, Limits: limits})
		recv(t, e.handled, "the heartbeat to be handled")
	}

	// A value outside 0 to 100, an unknown agent type, a type without a capacity, a window that is not
	// valid and a window twice are dropped.
	send(map[string][]wire.Limit{
		"claude":  {{Window: "five_hour", LeftPercent: ptr(140)}, {Window: "year", LeftPercent: ptr(10)}, {Window: "model:", LeftPercent: ptr(10)}},
		"nothing": {{Window: "week", LeftPercent: ptr(5)}},
		"codex":   {{Window: "week", LeftPercent: ptr(50)}},
	})
	if got := e.limitsOfAcc(); len(got) != 0 {
		t.Fatalf("limits after bad readings = %v, want none", got)
	}

	reset := e.clock.Now().Add(2 * time.Hour)
	send(map[string][]wire.Limit{"claude": {
		{Window: "five_hour", LeftPercent: ptr(62), ResetsAt: &reset},
		{Window: "week", LeftPercent: ptr(41)},
		{Window: "model:opus", LeftPercent: ptr(18)},
		{Window: "week", LeftPercent: ptr(1)},
	}})
	got := e.limitsOfAcc()
	if len(got) != 3 {
		t.Fatalf("limits = %v, want three windows", got)
	}
	five := got["five_hour"]
	if five.left == nil || *five.left != 62 || five.resetsAt == nil || !five.resetsAt.Equal(reset) || !five.observedAt.Equal(e.clock.Now()) {
		t.Fatalf("five hour = %+v, want 62 with its reset time observed now", five)
	}
	if w := got["week"]; w.left == nil || *w.left != 41 {
		t.Fatalf("week = %+v, want 41: the first of two readings of a window counts", w)
	}
	if m := got["model:opus"]; m.left == nil || *m.left != 18 {
		t.Fatalf("model:opus = %+v, want 18", m)
	}

	// A new list replaces the old one: a window that is gone is gone, a limit without a value keeps its reason.
	e.clock.Advance(15 * time.Second)
	observed := e.clock.Now().Add(-time.Minute)
	send(map[string][]wire.Limit{"claude": {
		{Window: "five_hour", Unavailable: wire.LimitNotReported, ResetsAt: &reset},
		{Window: "week", LeftPercent: ptr(40), ObservedAt: &observed},
	}})
	got = e.limitsOfAcc()
	if len(got) != 2 {
		t.Fatalf("limits = %v, want two windows", got)
	}
	if f := got["five_hour"]; f.left != nil || f.unavailable == nil || *f.unavailable != "not_reported" || f.resetsAt != nil {
		t.Fatalf("five hour = %+v, want no value, the reason not_reported and no reset time", f)
	}
	if w := got["week"]; w.left == nil || *w.left != 40 || !w.observedAt.Equal(observed) {
		t.Fatalf("week = %+v, want 40 observed when the runner read it", w)
	}

	// A reason that is not one of the fixed keys is stored as read_failed.
	send(map[string][]wire.Limit{"claude": {{Window: "week", Unavailable: "something the runner made up"}}})
	if w := e.limitsOfAcc()["week"]; w.unavailable == nil || *w.unavailable != "read_failed" {
		t.Fatalf("week = %+v, want read_failed", w)
	}

	// A heartbeat without limits keeps the last ones and their time: the scheduler treats an old reading as unknown.
	e.clock.Advance(15 * time.Second)
	c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
	recv(t, e.handled, "the heartbeat to be handled")
	if got := e.limitsOfAcc(); len(got) != 1 {
		t.Fatalf("limits after a heartbeat without any = %v, want the last one", got)
	}
}
