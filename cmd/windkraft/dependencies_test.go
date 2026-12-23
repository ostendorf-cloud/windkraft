// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestDependencyOutput(t *testing.T) {
	t.Parallel()
	open := gen.TaskDependency{Id: uuid.New(), Number: 12, Title: "Add the\x1b[31m cursor", State: gen.TaskStateActive, CreatedBy: gen.TaskCreatorAgent}
	waived := gen.TaskDependency{Id: uuid.New(), Number: 13, Title: "Other", State: gen.TaskStateBacklog, CreatedBy: gen.TaskCreatorUser, Waived: true}
	done := gen.TaskDependency{Id: uuid.New(), Number: 14, Title: "Done", State: gen.TaskStateDone, CreatedBy: gen.TaskCreatorUser}
	all := []gen.TaskDependency{open, waived, done}

	if got, want := dependencyText(waived), "#13 Other (backlog, started anyway)"; got != want {
		t.Errorf("dependencyText = %q, want %q", got, want)
	}
	task := gen.TaskSummary{Title: "Use it", State: gen.TaskStateActive, BlockedBy: all}
	if got, want := taskTitle(task), "Use it [waits for #12]"; got != want {
		t.Errorf("taskTitle = %q, want %q", got, want)
	}
	task.State = gen.TaskStateDone
	if got := taskTitle(task); got != "Use it" {
		t.Errorf("taskTitle of a done task = %q", got)
	}
}

func TestDependencyCommands(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	eleven, twelve := f.tasks[50-11], f.tasks[50-12]
	f.edit = func(task *gen.Task) {
		task.BlockedBy = []gen.TaskDependency{{Id: eleven.Id, Number: 11, Title: "Task 11", State: gen.TaskStateActive, CreatedBy: gen.TaskCreatorUser}}
	}

	t.Run("show names the links", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "show", "42")
		if r.code != 0 || !strings.Contains(r.out, "waits for:") || !strings.Contains(r.out, "#11 Task 11 (active)") {
			t.Errorf("code = %d, out = %q, err = %q", r.code, r.out, r.errOut)
		}
	})
	t.Run("update adds and removes", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "update", "42", "--blocked-by", "12", "--remove-blocked-by", "11")
		if r.code != 0 {
			t.Fatalf("code = %d, err = %q", r.code, r.errOut)
		}
		var in gen.TaskUpdate
		if err := json.Unmarshal([]byte(f.lastBody()), &in); err != nil || in.BlockedBy == nil || !slices.Equal(*in.BlockedBy, []uuid.UUID{twelve.Id}) {
			t.Errorf("body = %q", f.lastBody())
		}
	})
	t.Run("removing a link that is not there fails", func(t *testing.T) {
		before := f.count()
		r := run(t, envFor(srv), "", "tasks", "update", "42", "--remove-blocked-by", "13")
		if r.code != exitFailed || !strings.Contains(r.errOut, "13") || len(changesSince(f, before)) != 0 {
			t.Errorf("code = %d, err = %q", r.code, r.errOut)
		}
	})
	t.Run("start anyway", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "start-anyway", "42")
		if m, p := lastRequestOf(t, f); r.code != 0 || m != http.MethodPost || p != "/v1/tasks/"+task42.String()+"/start-anyway" {
			t.Errorf("code = %d, request = %s %s, err = %q", r.code, m, p, r.errOut)
		}
	})
}

func TestReportCommands(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	f.edit = func(task *gen.Task) {
		task.ReportCount = 2
		task.Reports = []gen.TaskReporter{{Task: gen.TaskReference{Number: 11, Title: "Task 11", State: gen.TaskStateCanceled}, Duplicate: true}}
		task.DuplicateOf = &gen.TaskReference{Number: 12, Title: "Task\x1b[2J 12", State: gen.TaskStateBacklog}
	}
	r := run(t, envFor(srv), "", "tasks", "show", "42")
	for _, want := range []string{"reported:", "2 times, again by #11", "duplicate of:", "#12 Task"} {
		if r.code != 0 || !strings.Contains(r.out, want) {
			t.Errorf("show lacks %q: %d %q %q", want, r.code, r.out, r.errOut)
		}
	}
	if strings.Contains(r.out, "\x1b") {
		t.Errorf("show passes a control sequence on: %q", r.out)
	}
	r = run(t, envFor(srv), "", "tasks", "reopen", "42")
	if m, p := lastRequestOf(t, f); r.code != 0 || m != http.MethodPost || p != "/v1/tasks/"+task42.String()+"/reopen" {
		t.Errorf("code = %d, request = %s %s, err = %q", r.code, m, p, r.errOut)
	}
}
