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
	t.Parallel()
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

	// A reading with a value is not replaced by one without: another runner of the account may know better.
	e.clock.Advance(15 * time.Second)
	observed := e.clock.Now().Add(-time.Minute)
	send(map[string][]wire.Limit{"claude": {
		{Window: "five_hour", Unavailable: wire.LimitNotReported},
		{Window: "week", LeftPercent: ptr(40), ObservedAt: &observed},
	}})
	got = e.limitsOfAcc()
	if len(got) != 3 {
		t.Fatalf("limits = %v, want the three windows to stay", got)
	}
	if f := got["five_hour"]; f.left == nil || *f.left != 62 {
		t.Fatalf("five hour = %+v, want 62 kept", f)
	}
	// An older reading does not replace a newer one, a newer one does.
	if w := got["week"]; w.left == nil || *w.left != 41 {
		t.Fatalf("week = %+v, want 41 kept: the reading of the runner is older", w)
	}
	e.clock.Advance(15 * time.Second)
	send(map[string][]wire.Limit{"claude": {{Window: "week", LeftPercent: ptr(39)}}})
	if w := e.limitsOfAcc()["week"]; w.left == nil || *w.left != 39 || !w.observedAt.Equal(e.clock.Now()) {
		t.Fatalf("week = %+v, want 39 observed now", w)
	}

	// A reason that is not one of the fixed keys is stored as read_failed, on a window that has no value yet.
	send(map[string][]wire.Limit{"claude": {{Window: "model:sonnet", Unavailable: "something the runner made up"}}})
	if w := e.limitsOfAcc()["model:sonnet"]; w.unavailable == nil || *w.unavailable != "read_failed" {
		t.Fatalf("model:sonnet = %+v, want read_failed", w)
	}

	// A window the runner does not report any more stays while its reading counts, and goes when it is too old to count.
	if _, err := e.pool.Exec(ctx, `UPDATE provider_account_limits SET observed_at = observed_at - interval '7 hours'`); err != nil {
		t.Fatal(err)
	}
	send(map[string][]wire.Limit{"claude": {{Window: "week", LeftPercent: ptr(30)}}})
	if got := e.limitsOfAcc(); len(got) != 1 || got["week"].left == nil || *got["week"].left != 30 {
		t.Fatalf("limits after seven hours = %v, want only the week", got)
	}
}

func TestTwoRunnersOnOneAccountDoNotOverwriteEachOther(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	second, token2 := e.addRunner("r2", true)
	for _, q := range []string{
		`INSERT INTO provider_accounts (name, family) VALUES ('acc', 'anthropic')`,
		`INSERT INTO runner_capacities (runner_id, agent_type, slots, account) SELECT id, 'claude', 1, 'acc' FROM runners`,
	} {
		if _, err := e.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	_ = second
	c1, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello of the first runner")
	c2, _, err := e.dial(token2)
	if err != nil {
		t.Fatal(err)
	}
	c2.sendJSON(wire.Hello{Type: wire.TypeHello, Protocol: wire.Protocol, Version: "1"})
	_ = expect[*wire.Welcome](c2)
	recv(t, e.reports.hellos, "hello of the second runner")

	send := func(c *client, limits ...wire.Limit) {
		c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat, Limits: map[string][]wire.Limit{"claude": limits}})
		recv(t, e.handled, "the heartbeat to be handled")
	}
	// The first runner read the limits. The second one had no run yet and reports that, at every heartbeat.
	send(c1, wire.Limit{Window: "five_hour", LeftPercent: ptr(62)}, wire.Limit{Window: "week", LeftPercent: ptr(41)})
	for range 3 {
		e.clock.Advance(15 * time.Second)
		send(c2, wire.Limit{Window: "five_hour", Unavailable: wire.LimitNotReported}, wire.Limit{Window: "week", Unavailable: wire.LimitNotReported})
	}
	got := e.limitsOfAcc()
	if f := got["five_hour"]; f.left == nil || *f.left != 62 || got["week"].left == nil || *got["week"].left != 41 {
		t.Fatalf("limits = %+v, want the readings of the first runner kept", got)
	}
}
