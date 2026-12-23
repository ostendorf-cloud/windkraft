// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

var groupID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000b1")

// newGroupsFake is the fake of the projects commands with one priority group.
func newGroupsFake(t *testing.T) (*fakeServer, map[string]string, *[]string) {
	t.Helper()
	f, env := newProjectsFake(t)
	projects := f.answer
	writes := &[]string{}
	group := gen.PriorityGroup{Id: groupID, Name: "Customer work", Position: 1, ProjectCount: 2}
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		reply := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		}
		if r.Method != http.MethodGet {
			*writes = append(*writes, r.Method+" "+r.URL.Path+" "+strings.TrimSpace(f.lastBody()))
		}
		switch path := r.URL.Path; {
		case path == "/v1/priority-groups" && r.Method == http.MethodGet:
			reply(http.StatusOK, gen.PriorityGroupList{Items: []gen.PriorityGroup{group}})
		case path == "/v1/priority-groups":
			reply(http.StatusCreated, group)
		case path == "/v1/priority-groups/"+groupID.String() && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case path == "/v1/priority-groups/"+groupID.String():
			reply(http.StatusOK, group)
		case path == "/v1/projects/"+shopID.String()+"/priority-group":
			reply(http.StatusOK, project(shopID, "shop-api"))
		default:
			return projects(w, r)
		}
		return true
	}
	return f, env, writes
}

func TestPriorityGroupsCommands(t *testing.T) {
	t.Parallel()
	id := groupID.String()
	shop := "/v1/projects/" + shopID.String()
	tests := []struct {
		name   string
		args   []string
		writes []string
		out    string
	}{
		{"list", []string{"priority-groups", "list"}, nil, "NUMBER  ID"},
		{"list as JSON", []string{"priority-groups", "list", "-o", "json"}, nil, `"project_count": 2`},
		{
			"create",
			[]string{"priority-groups", "create", "Customer work"},
			[]string{`POST /v1/priority-groups {"name":"Customer work"}`},
			"Created priority group 1, Customer work",
		},
		{
			"update by name",
			[]string{"priority-groups", "update", "customer work", "--position", "1", "--name", " Work "},
			[]string{`PATCH /v1/priority-groups/` + id + ` {"name":"Work","position":1}`},
			"Changed priority group 1",
		},
		{
			"delete",
			[]string{"priority-groups", "delete", "Customer work"},
			[]string{`DELETE /v1/priority-groups/` + id + ` `},
			"Projects now without a group: 2",
		},
		{
			"delete as JSON",
			[]string{"priority-groups", "delete", id, "-o", "json"},
			[]string{`DELETE /v1/priority-groups/` + id + ` `},
			`"name": "Customer work"`,
		},
		{
			"a project into a group",
			[]string{"projects", "update", "shop-api", "--priority-group", "Customer work"},
			[]string{`PUT ` + shop + `/priority-group {"priority_group_id":"` + id + `"}`},
			"Changed project shop-api",
		},
		{
			"a project out of its group",
			[]string{"projects", "update", "shop-api", "--no-priority-group"},
			[]string{`PUT ` + shop + `/priority-group {"priority_group_id":null}`},
			"Changed project shop-api",
		},
		{
			"other fields first",
			[]string{"projects", "update", "shop-api", "--priority-group", id, "--name", "shop"},
			[]string{`PATCH ` + shop + ` {"name":"shop"}`, `PUT ` + shop + `/priority-group {"priority_group_id":"` + id + `"}`},
			"Changed project",
		},
		{"show without a group", []string{"projects", "show", "shop-api"}, nil, "priority group     none"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, env, writes := newGroupsFake(t)
			r := run(t, env, "", tc.args...)
			if r.code != 0 || !strings.Contains(r.out, tc.out) {
				t.Fatalf("%v = %d %q %q, want %q", tc.args, r.code, r.out, r.errOut, tc.out)
			}
			// The body of a request without one is empty, so the line ends in a blank.
			if strings.Join(*writes, "\n") != strings.Join(tc.writes, "\n") {
				t.Errorf("writes = %q, want %q", *writes, tc.writes)
			}
		})
	}
}

func TestPriorityGroupsCommandsRefuse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"priority-groups", "update", "Customer work"}, exitUsage, "give --name or --position"},
		{[]string{"priority-groups", "update", "Customer work", "--position", "0"}, exitUsage, "--position is 0"},
		{[]string{"priority-groups", "update", "Customer work", "--name", "  "}, exitUsage, "the name is empty"},
		{[]string{"priority-groups", "delete", "nobody"}, exitFailed, `no priority group named "nobody"`},
		{[]string{"projects", "update", "shop-api", "--priority-group", "a", "--no-priority-group"}, exitUsage, "exclude each other"},
		// An unknown group changes nothing, also not the other fields.
		{[]string{"projects", "update", "shop-api", "--name", "x", "--priority-group", "nobody"}, exitFailed, `no priority group named "nobody"`},
	}
	for _, tc := range tests {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()
			_, env, writes := newGroupsFake(t)
			r := run(t, env, "", tc.args...)
			if r.code != tc.code || !strings.Contains(r.errOut, tc.err) {
				t.Errorf("= %d %q, want %d %q", r.code, r.errOut, tc.code, tc.err)
			}
			if len(*writes) != 0 {
				t.Errorf("writes = %q", *writes)
			}
		})
	}
}

func TestProjectsUpdateSaysWhatIsSavedWhenTheGroupFails(t *testing.T) {
	t.Parallel()
	f, env, _ := newGroupsFake(t)
	groups := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPut {
			writeProblem(w, http.StatusBadRequest, gen.ValidationFailed, "The request is not valid")
			return true
		}
		return groups(w, r)
	}
	r := run(t, env, "", "projects", "update", "shop-api", "--name", "x", "--priority-group", "Customer work")
	if r.code != exitFailed || !strings.Contains(r.errOut, "the other changes are saved") {
		t.Errorf("= %d %q", r.code, r.errOut)
	}
}

func TestTasksShowThePlace(t *testing.T) {
	t.Parallel()
	named := "Customer work"
	tests := []struct {
		name     string
		priority gen.Priority
		group    *gen.PriorityGroupPlace
		want     string
	}{
		{"without groups", gen.PriorityHigh, nil, ""},
		{"in a group", gen.PriorityHigh, &gen.PriorityGroupPlace{Number: 3, Name: &named}, "group 3, high\n"},
		{"without a group of its own", gen.PriorityNormal, &gen.PriorityGroupPlace{Number: 5}, "group 5 (no group of its own), normal\n"},
		{"urgent", gen.PriorityUrgent, &gen.PriorityGroupPlace{Number: 3, Name: &named}, "urgent\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, srv := newFake(t)
			f.edit = func(task *gen.Task) { task.Priority, task.PriorityGroup = tc.priority, tc.group }
			r := run(t, envFor(srv), "", "tasks", "show", task42.String())
			if r.code != 0 {
				t.Fatalf("= %d %q", r.code, r.errOut)
			}
			_, after, found := strings.Cut(r.out, "place:")
			line, _, _ := strings.Cut(after, "\n")
			switch {
			case tc.want == "" && found:
				t.Errorf("a place without groups: %q", r.out)
			case tc.want != "" && strings.TrimSpace(line)+"\n" != tc.want:
				t.Errorf("place = %q, want %q", strings.TrimSpace(line), tc.want)
			}
		})
	}
}

func TestTasksAttentionShowsTheGroup(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	grouped := summary(1, task42, "grouped")
	grouped.PriorityGroup = &gen.PriorityGroupPlace{Number: 3}
	loose, project := summary(2, uuid.New(), "loose"), "shop-api"
	f.inbox = []gen.InboxItem{
		{Task: &grouped, ProjectName: &project, Reason: gen.InboxReasonHumanStep},
		{Task: &loose, ProjectName: &project, Reason: gen.InboxReasonHumanStep},
	}
	r := run(t, envFor(srv), "", "tasks", "list", "--attention")
	lines := strings.Split(strings.TrimSpace(r.out), "\n")
	if r.code != 0 || len(lines) != 3 {
		t.Fatalf("= %d %q %q", r.code, r.out, r.errOut)
	}
	for i, want := range []string{"GROUP", "3", "-"} {
		fields := strings.Fields(lines[i])
		if len(fields) < 5 || fields[4] != want {
			t.Errorf("line %d = %q, want %q in the column GROUP", i, lines[i], want)
		}
	}
}
