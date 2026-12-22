// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestHeartbeatStoresTheWaitsOfChecks(t *testing.T) {
	e := newEnv(t)
	const insert = `INSERT INTO checks (task_id, runner_id, step_key, action, timeout_seconds) VALUES ($1, $2, 'ci', 'wait_for_ci', 60) RETURNING id`
	mine := e.seedRun(e.runnerID, "running")
	check := e.queryID(insert, mine.TaskID, e.runnerID)
	// A wait left from a connection before.
	e.exec("UPDATE checks SET limited_until = now() + interval '1 hour' WHERE id = $1", check)

	otherRunner, _ := e.addRunner("r2", true)
	theirs := e.queryID(`INSERT INTO tasks (project_id, title, state, created_by) SELECT project_id, 'Another task', 'new', 'agent' FROM tasks WHERE id = $1 RETURNING id`, mine.TaskID)
	foreign := e.queryID(insert, theirs, otherRunner)

	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	type stored struct {
		until  *time.Time
		waited int
	}
	read := func(id uuid.UUID) (s stored) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), "SELECT limited_until, limit_waited_seconds FROM checks WHERE id = $1", id).Scan(&s.until, &s.waited); err != nil {
			t.Fatal(err)
		}
		return s
	}
	send := func(limits ...wire.CheckLimit) {
		t.Helper()
		c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat, CheckLimits: limits})
		recv(t, e.handled, "the heartbeat to be handled")
	}
	events := func() int { return e.bus.count(events.KindTask, mine.TaskID) }

	send()
	if got := read(check); got.until != nil || events() != 1 {
		t.Fatalf("a heartbeat without the field: %+v, %d events", got, events())
	}

	until := e.clock.Now().Add(time.Hour).Truncate(time.Second)
	send(wire.CheckLimit{CheckID: check, Until: until, WaitedSeconds: 3600}, wire.CheckLimit{CheckID: foreign, Until: until, WaitedSeconds: 3600})
	if got := read(check); got.until == nil || !got.until.Equal(until) || got.waited != 3600 || events() != 2 {
		t.Fatalf("stored %+v, %d events", got, events())
	}
	if got := read(foreign); got.until != nil || got.waited != 0 {
		t.Fatalf("a check of another runner: %+v", got)
	}

	// The same again is no change, and the waited time never shrinks.
	send(wire.CheckLimit{CheckID: check, Until: until, WaitedSeconds: -5})
	if got := read(check); got.waited != 3600 || events() != 2 {
		t.Fatalf("stored %+v, %d events", got, events())
	}

	// An entry without an ID or too far ahead is dropped, so the check waits no longer.
	send(wire.CheckLimit{Until: until}, wire.CheckLimit{CheckID: check, Until: e.clock.Now().Add(25 * time.Hour), WaitedSeconds: 9000})
	if got := read(check); got.until != nil || got.waited != 3600 || events() != 3 {
		t.Fatalf("after bad values: %+v, %d events", got, events())
	}

	send(wire.CheckLimit{CheckID: check, Until: until, WaitedSeconds: 1 << 30})
	if got := read(check); got.waited != 6*3600 {
		t.Fatalf("waited = %d, want six hours", got.waited)
	}

	e.exec("UPDATE checks SET state = 'canceled', limited_until = NULL WHERE id = $1", check)
	before := events()
	send(wire.CheckLimit{CheckID: check, Until: until, WaitedSeconds: 1})
	if got := read(check); got.until != nil || events() != before {
		t.Fatalf("a finished check: %+v, %d events", got, events())
	}
}
