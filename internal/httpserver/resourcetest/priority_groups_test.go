// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// group creates a priority group, the last one.
func (e *env) group(name string) gen.PriorityGroup {
	e.t.Helper()
	return decode[gen.PriorityGroup](e.t, e.do(http.MethodPost, "/priority-groups", map[string]any{"name": name}), http.StatusCreated)
}

// putInGroup puts a project into a group, nil takes it out.
func (e *env) putInGroup(project uuid.UUID, group *uuid.UUID) gen.Project {
	e.t.Helper()
	return decode[gen.Project](e.t, e.do(http.MethodPut, "/projects/"+project.String()+"/priority-group",
		map[string]any{"priority_group_id": group}), http.StatusOK)
}

// groupList returns the groups as "number name count".
func (e *env) groupList() []string {
	e.t.Helper()
	list := decode[gen.PriorityGroupList](e.t, e.do(http.MethodGet, "/priority-groups", nil), http.StatusOK)
	out := []string{}
	for _, g := range list.Items {
		out = append(out, strconv.Itoa(g.Position)+" "+g.Name+" "+strconv.Itoa(g.ProjectCount))
	}
	return out
}

func (e *env) expectGroups(want ...string) {
	e.t.Helper()
	if got := e.groupList(); !slices.Equal(got, want) {
		e.t.Errorf("groups = %v, want %v", got, want)
	}
}

func TestPriorityGroups(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.expectGroups()
	a := e.group("a")
	e.group("b")
	c := e.group("c")
	if c.Position != 3 || c.ProjectCount != 0 {
		t.Errorf("third group = %+v", c)
	}
	path := func(g gen.PriorityGroup) string { return "/priority-groups/" + g.Id.String() }
	change := func(g gen.PriorityGroup, body map[string]any) gen.PriorityGroup {
		t.Helper()
		return decode[gen.PriorityGroup](t, e.do(http.MethodPatch, path(g), body), http.StatusOK)
	}

	// Up, down and both fields at once. The others move.
	if got := change(c, map[string]any{"position": 1}); got.Position != 1 {
		t.Errorf("moved up = %+v", got)
	}
	e.expectGroups("1 c 0", "2 a 0", "3 b 0")
	change(c, map[string]any{"position": 3})
	e.expectGroups("1 a 0", "2 b 0", "3 c 0")
	change(a, map[string]any{"position": 2, "name": "first"})
	e.expectGroups("1 b 0", "2 first 0", "3 c 0")
	change(a, map[string]any{"position": 2})
	e.expectGroups("1 b 0", "2 first 0", "3 c 0")

	_, project := e.taskFlow()
	in := e.putInGroup(project.Id, &a.Id)
	if in.PriorityGroupId == nil || *in.PriorityGroupId != a.Id {
		t.Errorf("project = %+v", in)
	}
	e.expectGroups("1 b 0", "2 first 1", "3 c 0")
	// Other changes of the project keep the group.
	kept := decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"name": "renamed"}), http.StatusOK)
	if kept.PriorityGroupId == nil {
		t.Error("a change of the project took it out of its group")
	}
	if out := e.putInGroup(project.Id, nil); out.PriorityGroupId != nil {
		t.Errorf("taken out = %+v", out)
	}
	e.putInGroup(project.Id, &a.Id)

	// An archived project does not count.
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"archived": true}), http.StatusOK)
	e.expectGroups("1 b 0", "2 first 0", "3 c 0")

	// Removing from the middle closes the gap and frees the projects.
	if rec := e.do(http.MethodDelete, path(a), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body.String())
	}
	e.expectGroups("1 b 0", "2 c 0")
	if got := decode[gen.Project](t, e.do(http.MethodGet, "/projects/"+project.Id.String(), nil), http.StatusOK); got.PriorityGroupId != nil {
		t.Errorf("project of a removed group = %v", got.PriorityGroupId)
	}

	expectField(t, expectProblem(t, e.do(http.MethodPost, "/priority-groups", map[string]any{"name": "b"}), http.StatusBadRequest, gen.ValidationFailed), "name", gen.NotUnique)
	expectField(t, expectProblem(t, e.do(http.MethodPatch, path(c), map[string]any{"name": "b"}), http.StatusBadRequest, gen.ValidationFailed), "name", gen.NotUnique)
	expectField(t, expectProblem(t, e.do(http.MethodPatch, path(c), map[string]any{"position": 3}), http.StatusBadRequest, gen.ValidationFailed), "position", gen.OutOfRange)
	expectProblem(t, e.do(http.MethodPatch, path(c), map[string]any{"position": 0}), http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPost, "/priority-groups", map[string]any{"name": ""}), http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPost, "/priority-groups", map[string]any{"name": strings.Repeat("x", 101)}), http.StatusBadRequest, gen.ValidationFailed)

	unknown := uuid.NewString()
	expectProblem(t, e.do(http.MethodPatch, "/priority-groups/"+unknown, map[string]any{"name": "x"}), http.StatusNotFound, gen.NotFound)
	expectProblem(t, e.do(http.MethodDelete, "/priority-groups/"+unknown, nil), http.StatusNotFound, gen.NotFound)
	expectProblem(t, e.do(http.MethodPut, "/projects/"+unknown+"/priority-group", map[string]any{"priority_group_id": nil}), http.StatusNotFound, gen.NotFound)
	expectField(t, expectProblem(t, e.do(http.MethodPut, "/projects/"+project.Id.String()+"/priority-group", map[string]any{"priority_group_id": unknown}),
		http.StatusBadRequest, gen.ValidationFailed), "priority_group_id", gen.UnknownPriorityGroup)
}

func TestPriorityGroupsStopAtFifty(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i := range 50 {
		e.group("group " + strconv.Itoa(i))
	}
	expectProblem(t, e.do(http.MethodPost, "/priority-groups", map[string]any{"name": "one more"}), http.StatusConflict, gen.InvalidState)
	if n := len(e.groupList()); n != 50 {
		t.Errorf("groups = %d", n)
	}
}

func TestPriorityGroupsMovedAtTheSameTimeKeepTheirNumbers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var groups []gen.PriorityGroup
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		groups = append(groups, e.group(name))
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			g := groups[i%len(groups)]
			rec := e.do(http.MethodPatch, "/priority-groups/"+g.Id.String(), map[string]any{"position": 1 + (i*3)%len(groups)})
			if rec.Code != http.StatusOK {
				t.Errorf("move = %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
	wg.Wait()
	list := decode[gen.PriorityGroupList](t, e.do(http.MethodGet, "/priority-groups", nil), http.StatusOK)
	for i, g := range list.Items {
		if g.Position != i+1 {
			t.Errorf("positions have a gap or a repeat: %+v", list.Items)
			break
		}
	}
	if len(list.Items) != len(groups) {
		t.Errorf("groups = %+v", list.Items)
	}
}

func TestTasksNameTheirPriorityGroup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	task := e.newTask(project.Id, "t")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: "run_failed"})

	check := func(when string, want *gen.PriorityGroupPlace) {
		t.Helper()
		list := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks", nil), http.StatusOK)
		inbox := decode[gen.InboxList](t, e.do(http.MethodGet, "/inbox", nil), http.StatusOK)
		board := decode[gen.Board](t, e.do(http.MethodGet, "/projects/"+project.Id.String()+"/board", nil), http.StatusOK)
		var onBoard []gen.TaskSummary
		for _, c := range board.Columns {
			onBoard = append(onBoard, c.Tasks...)
		}
		if len(list.Items) != 1 || len(inbox.Items) != 1 || len(onBoard) != 1 {
			t.Fatalf("%s: list %d, inbox %d, board %d", when, len(list.Items), len(inbox.Items), len(onBoard))
		}
		for where, got := range map[string]*gen.PriorityGroupPlace{
			"task": e.getTask(task.Id).PriorityGroup, "list": list.Items[0].PriorityGroup,
			"inbox": inbox.Items[0].Task.PriorityGroup, "board": onBoard[0].PriorityGroup,
		} {
			switch {
			case want == nil && got == nil:
			case want == nil || got == nil || got.Number != want.Number || (got.Name == nil) != (want.Name == nil) ||
				got.Name != nil && *got.Name != *want.Name:
				t.Errorf("%s, %s: priority_group = %+v, want %+v", when, where, got, want)
			}
		}
	}

	check("without groups", nil)
	first := e.group("first")
	e.group("second")
	check("without a group of its own", &gen.PriorityGroupPlace{Number: 2})
	e.putInGroup(project.Id, &first.Id)
	name := "first"
	check("in the first group", &gen.PriorityGroupPlace{Number: 1, Name: &name})
}

func TestSettingAPriorityGroupKeepsTheDefaultBranchState(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.holdFlow().Id)
	e.look(project, "aaaaaaa", "failure")
	group := e.group("Customer work")

	for _, to := range []*uuid.UUID{&group.Id, nil} {
		got := e.putInGroup(project.Id, to).DefaultBranchChecks
		if got == nil || got.State != gen.DefaultBranchState("red") || got.MergeHold == nil {
			t.Errorf("default branch after setting the group %v = %+v, want red with a hold", to, got)
		}
	}
}
