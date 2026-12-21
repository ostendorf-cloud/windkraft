// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

var (
	initiative7 = uuid.MustParse("0192f0a0-0000-7000-8000-0000000007aa")
	conditionID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000cc")
)

const planJSON = `{"tasks":[
 {"key":"a-api","project_id":"0192f0a0-0000-7000-8000-0000000000a1","title":"API","description":"Do it."},
 {"key":"b-ui","project_id":"0192f0a0-0000-7000-8000-0000000000a1","title":"UI","description":"Do it.",
  "conditions":[{"kind":"task_done","task_key":"a-api"}]}]}`

func planFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// initiativeServer answers the list of initiatives, the plan and the removal of a condition.
func initiativeServer(f *fakeServer) {
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		reply := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			if v != nil {
				_ = json.NewEncoder(w).Encode(v)
			}
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/initiatives":
			reply(http.StatusOK, gen.InitiativeList{Items: []gen.InitiativeSummary{{Id: initiative7, Number: 7}}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/initiatives/"+initiative7.String()+"/plan":
			var in gen.InitiativePlan
			_ = json.Unmarshal([]byte(f.lastBody()), &in)
			out := gen.InitiativePlanResult{}
			for i, t := range in.Tasks {
				s := summary(60+i, uuid.New(), t.Title)
				s.OpenConditions = i
				out.Tasks = append(out.Tasks, gen.PlannedTaskResult{Key: t.Key, Reused: i == 0, Task: s})
			}
			reply(http.StatusOK, out)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/tasks/"+task42.String()+"/conditions/"+conditionID.String():
			reply(http.StatusNoContent, nil)
		default:
			return false
		}
		return true
	}
}

func TestInitiativesPlan(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	initiativeServer(f)
	file := planFile(t, planJSON)

	r := run(t, envFor(srv), "", "initiatives", "plan", "7", "--file", file)
	if r.code != 0 {
		t.Fatalf("code = %d: %s", r.code, r.errOut)
	}
	for _, want := range []string{"a-api", "#60", "reused", "b-ui", "#61", "created", "1 condition", "nothing"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("stdout lacks %q: %q", want, r.out)
		}
	}
	if m, p := lastRequestOf(t, f); m != http.MethodPost || p != "/v1/initiatives/"+initiative7.String()+"/plan" {
		t.Errorf("request = %s %s", m, p)
	}
	if !strings.Contains(f.lastBody(), `"task_key":"a-api"`) {
		t.Errorf("body = %s", f.lastBody())
	}

	validJSON(t, run(t, envFor(srv), planJSON, "initiatives", "plan", initiative7.String(), "--file", "-", "-o", "json"))
}

func TestInitiativesPlanRefusals(t *testing.T) {
	t.Parallel()
	_, srv := newFake(t)
	tests := []struct {
		name string
		args []string
		in   string
		want string
	}{
		{"no file", []string{"initiatives", "plan", "7"}, "", "--file is required"},
		{"not JSON", []string{"initiatives", "plan", "7", "--file", "-"}, "nope", "not a valid plan"},
		{"a field the plan does not have", []string{"initiatives", "plan", "7", "--file", "-"}, `{"tasks":[],"extra":1}`, "not a valid plan"},
		{"no tasks", []string{"initiatives", "plan", "7", "--file", "-"}, `{"tasks":[]}`, "no tasks"},
		{"no such file", []string{"initiatives", "plan", "7", "--file", "/nonexistent/plan.json"}, "", "read the plan file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := run(t, envFor(srv), tt.in, tt.args...)
			if r.code == 0 || !strings.Contains(r.errOut, tt.want) {
				t.Errorf("code = %d, stderr = %q, want %q", r.code, r.errOut, tt.want)
			}
		})
	}
	if r := run(t, envFor(srv), planJSON, "initiatives", "plan", "7", "--file", "-"); r.code == 0 {
		t.Errorf("an unknown initiative number succeeded: %q", r.out)
	}
}

func TestTasksConditionsRemove(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	initiativeServer(f)

	r := run(t, envFor(srv), "", "tasks", "conditions", "remove", "42", conditionID.String())
	if r.code != 0 || !strings.Contains(r.out, "Removed the condition from task #42") {
		t.Fatalf("code = %d, out = %q, err = %q", r.code, r.out, r.errOut)
	}
	if m, p := lastRequestOf(t, f); m != http.MethodDelete || p != "/v1/tasks/"+task42.String()+"/conditions/"+conditionID.String() {
		t.Errorf("request = %s %s", m, p)
	}
	validJSON(t, run(t, envFor(srv), "", "tasks", "conditions", "remove", "42", conditionID.String(), "-o", "json"))

	if r := run(t, envFor(srv), "", "tasks", "conditions", "remove", "42", "nope"); r.code != exitUsage {
		t.Errorf("a wrong condition ID gave code %d", r.code)
	}
}
