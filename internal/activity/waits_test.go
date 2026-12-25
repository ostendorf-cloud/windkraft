// SPDX-License-Identifier: Elastic-2.0

package activity_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/activity"
)

// done inserts a task that became done at the minute, or has another state.
func (w *world) done(title, state string, minute int) uuid.UUID {
	w.t.Helper()
	return w.insert(`INSERT INTO tasks (project_id, title, state, created_by, state_changed_at)
		VALUES ($1, $2, $3, 'agent', $4) RETURNING id`, w.project, title, state, at(minute))
}

// humanStay is a wait at a human step of a task, from and to in minutes.
func (w *world) humanStay(task uuid.UUID, audience string, from, to int) {
	w.t.Helper()
	w.stay(task, "active", "waiting_for_person", audience, "", from, to)
}

// request is a request for a person that was opened and closed again.
func (w *world) request(task uuid.UUID, opened int) {
	w.t.Helper()
	w.insert(`INSERT INTO human_requests (id, task_id, step_key, kind, outcomes, created_at, closed_at, resolution)
		VALUES (uuidv7(), $1, 'build', 'approval', '{approve}', $2, $2, 'canceled') RETURNING id`, task, at(opened))
}

func TestDoneWaits(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	// The history starts with the oldest stay.
	w.stay(w.task, "new", "", "", "", 0, 1)
	if _, err := w.pool.Exec(t.Context(), `UPDATE task_stays SET created_at = $1`, at(0)); err != nil {
		t.Fatal(err)
	}

	// Two waits, one of them before the range. Time of the orchestrator, needs
	// attention and the backlog do not count.
	several := w.done("several", "done", 200)
	w.request(several, 10)
	w.humanStay(several, "person", 10, 20)
	w.humanStay(several, "orchestrator", 110, 130)
	w.humanStay(several, "person", 130, 135)
	w.stay(several, "needs_attention", "", "person", "", 135, 150)
	w.stay(several, "backlog", "", "", "", 150, 160)
	quiet := w.done("quiet", "done", 100)
	early := w.done("older than the history", "done", 120)
	w.request(early, -1)
	w.humanStay(early, "person", 2, 3)
	unnamed := w.done("empty audience", "done", 120)
	w.request(unnamed, 30)
	w.humanStay(unnamed, "", 30, 40)
	// Left out: not done, or done outside the range.
	for _, id := range []uuid.UUID{
		w.done("open", "new", 120), w.done("canceled", "canceled", 120),
		w.done("before", "done", 99), w.done("at the end", "done", 300),
	} {
		w.humanStay(id, "person", 40, 50)
	}

	read := func(retention time.Duration, now int) map[uuid.UUID]activity.DoneWait {
		t.Helper()
		list, err := activity.New(w.pool, retention).DoneWaits(t.Context(), at(100), at(300), at(now))
		if err != nil {
			t.Fatalf("DoneWaits: %v", err)
		}
		out := map[uuid.UUID]activity.DoneWait{}
		for _, d := range list {
			d.Number = 0
			out[d.ID] = d
		}
		return out
	}
	want := map[uuid.UUID]activity.DoneWait{
		several: {ID: several, Title: "several", Seconds: 15 * 60, Known: true},
		quiet:   {ID: quiet, Title: "quiet", Known: true},
		early:   {ID: early, Title: "older than the history", Seconds: 60},
		unnamed: {ID: unnamed, Title: "empty audience"},
	}
	if diff := cmp.Diff(want, read(0, 400)); diff != "" {
		t.Errorf("waits (-want +got):\n%s", diff)
	}
	// The retention keeps from minute 20 on: the request of minute 10 is older.
	if got := read(380*time.Minute, 400)[several]; got.Known {
		t.Errorf("a wait older than the retention = %+v, want unknown", got)
	}
}
