// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// freeSlots is an installation with a built-in orchestrator that starts tasks of
// others by itself, one runner with two slots and a task a person filed into the
// backlog.
type freeSlots struct {
	*conversationEnv
	project gen.Project
	task    uuid.UUID
}

func newFreeSlots(t *testing.T) *freeSlots {
	t.Helper()
	e := newConversationEnv(t)
	e.authority("start_others", "alone")
	f := &freeSlots{conversationEnv: e, project: e.project}
	f.task = f.filedByPerson(e.project.Id, "Later", "normal")
	return f
}

func (e *freeSlots) filedByPerson(project uuid.UUID, title, priority string) uuid.UUID {
	e.t.Helper()
	return decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks",
		map[string]any{"project_id": project, "title": title, "priority": priority, "state": "backlog"}), http.StatusCreated).Id
}

func (e *freeSlots) woken() int {
	e.t.Helper()
	return e.events("kind = 'free_slots'")
}

func TestFreeSlotsWakeATurnAtMostOncePerHalfHour(t *testing.T) {
	t.Parallel()
	e := newFreeSlots(t)
	e.tick()
	if n := e.woken(); n != 1 {
		t.Fatalf("%d events, want 1", n)
	}
	start := e.turn()
	for _, want := range []string{"free and no task is ready", `See "Backlog you may start".`, "Later", e.task.String()} {
		if !strings.Contains(start.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, start.Brief)
		}
	}
	e.finish(start, done(nil))
	e.later(29 * time.Minute)
	e.tick()
	if n := e.woken(); n != 1 {
		t.Fatalf("%d events within half an hour, want 1", n)
	}
	e.later(2 * time.Minute)
	e.tick()
	if n := e.woken(); n != 2 {
		t.Errorf("%d events after half an hour, want 2", n)
	}
}

func TestWhatFreeSlotsDoNotWakeFor(t *testing.T) {
	t.Parallel()
	cases := map[string]func(e *freeSlots){
		"ask first": func(e *freeSlots) { e.authority("start_others", "ask") },
		"never":     func(e *freeSlots) { e.authority("start_others", "never") },
		"no free slot": func(e *freeSlots) {
			e.exec("UPDATE runner_capacities SET slots = 0")
		},
		"a paused scheduler": func(e *freeSlots) { e.exec("UPDATE settings SET scheduler_paused = true") },
		"a held task": func(e *freeSlots) {
			decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+e.task.String()+"/hold", holdBody("Not yet.", nil)), http.StatusOK)
		},
		"a task with an open dependency": func(e *freeSlots) {
			other := e.filedByPerson(e.project.Id, "Before", "normal")
			decode[gen.Task](e.t, e.do(http.MethodPatch, "/tasks/"+e.task.String(), map[string]any{"blocked_by": []uuid.UUID{other}}), http.StatusOK)
			decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks/"+other.String()+"/hold", holdBody("Not yet.", nil)), http.StatusOK)
		},
		"a task from a source": func(e *freeSlots) {
			e.exec("UPDATE tasks SET created_by = 'source', created_by_user_id = NULL WHERE id = $1", e.task)
		},
		"no runner that may take the project": func(e *freeSlots) {
			e.exec("UPDATE provider_accounts SET billing = 'unknown'")
		},
	}
	for name, setUp := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newFreeSlots(t)
			setUp(e)
			e.tick()
			if n := e.woken(); n != 0 {
				t.Errorf("%d events", n)
			}
		})
	}
}

// Its own tasks wake only when it may start them alone.
func TestFreeSlotsForAnOwnTaskNeedTasksAlone(t *testing.T) {
	t.Parallel()
	for mode, want := range map[string]int{"alone": 1, "ask": 0} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			e := newFreeSlots(t)
			e.exec("UPDATE tasks SET backlog_by_orchestrator = true WHERE id = $1", e.task)
			e.authority("tasks", mode)
			e.tick()
			if n := e.woken(); n != want {
				t.Errorf("%d events, want %d", n, want)
			}
		})
	}
}

// The list starts with the place from the priority group of the project and the
// priority of the task.
func TestTheStartableBacklogIsInTheOrderOfTheScheduler(t *testing.T) {
	t.Parallel()
	e := newFreeSlots(t)
	group := func(name string) gen.PriorityGroup {
		return decode[gen.PriorityGroup](t, e.do(http.MethodPost, "/priority-groups", map[string]any{"name": name}), http.StatusCreated)
	}
	first, last := group("first"), group("last")
	flow := e.workflow("other", "build")
	into := func(name string, g gen.PriorityGroup) uuid.UUID {
		id := e.schedEnv.project(name, flow.Id).Id
		e.exec("UPDATE projects SET priority_group_id = $2 WHERE id = $1", id, g.Id)
		return id
	}
	high, low := into("high", first), into("low", last)
	e.exec("UPDATE projects SET priority_group_id = $2 WHERE id = $1", e.project.Id, last.Id)
	lowNormal := e.filedByPerson(low, "low normal", "normal")
	highLow := e.filedByPerson(high, "high low", "low")
	highNormal := e.filedByPerson(high, "high normal", "normal")
	urgent := e.filedByPerson(low, "urgent", "urgent")
	e.exec("UPDATE tasks SET created_at = now() - interval '1 hour' WHERE id = $1", e.task)

	rows, err := sqlcgen.New(e.pool).ListStartableBacklog(t.Context(), sqlcgen.ListStartableBacklogParams{
		Others: true, AfterPlace: -2, PageSize: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []uuid.UUID
	for _, r := range rows {
		got = append(got, r.ID)
	}
	want := []uuid.UUID{urgent, highNormal, e.task, lowNormal, highLow}
	// The place of a low task in the first group and of a normal one in the second is the same: age decides.
	if !slices.Equal(got, want) {
		var titles []string
		for _, r := range rows {
			titles = append(titles, r.Title)
		}
		t.Errorf("order = %v", titles)
	}
}
