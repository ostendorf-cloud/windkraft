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

var task43 = uuid.MustParse("0192f0a0-0000-7000-8000-000000000043")

// ackPaths returns the method and path of every request that is not a read.
func ackPaths(f *fakeServer) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests {
		if r.Method == http.MethodPost {
			out = append(out, r.URL.Path)
		}
	}
	return out
}

// ackFake answers the acknowledge calls with 204. A task listed in refuse is answered with a conflict.
func ackFake(t *testing.T, refuse ...uuid.UUID) (*fakeServer, map[string]string) {
	t.Helper()
	f, srv := newFake(t)
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost {
			return false
		}
		if r.URL.Path == "/v1/inbox/done/acknowledge" {
			w.WriteHeader(http.StatusNoContent)
			return true
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/v1/tasks/"); ok {
			id, _ := strings.CutSuffix(rest, "/acknowledge")
			if slices.ContainsFunc(refuse, func(u uuid.UUID) bool { return u.String() == id }) {
				writeProblem(w, http.StatusConflict, gen.InvalidState, "The task is not finished")
				return true
			}
			w.WriteHeader(http.StatusNoContent)
			return true
		}
		return false
	}
	return f, envFor(srv)
}

func TestTasksAcknowledgeInOrder(t *testing.T) {
	t.Parallel()
	f, env := ackFake(t)
	r := run(t, env, "", "tasks", "acknowledge", "42", "#43")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	want := []string{"/v1/tasks/" + task42.String() + "/acknowledge", "/v1/tasks/" + task43.String() + "/acknowledge"}
	if got := ackPaths(f); !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	if r.out != "Acknowledged task #42\nAcknowledged task #43\n" {
		t.Errorf("output = %q", r.out)
	}
}

func TestTasksAcknowledgeAll(t *testing.T) {
	t.Parallel()
	f, env := ackFake(t)
	r := run(t, env, "", "tasks", "acknowledge", "--all")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	if got := ackPaths(f); !slices.Equal(got, []string{"/v1/inbox/done/acknowledge"}) {
		t.Errorf("calls = %v", got)
	}
	if r.out != "Acknowledged all finished tasks\n" {
		t.Errorf("output = %q", r.out)
	}
	if r := run(t, env, "", "tasks", "acknowledge", "--all", "-o", "json"); r.code != 0 || strings.TrimSpace(r.out) != "{}" {
		t.Errorf("json = %d %q", r.code, r.out)
	}
}

func TestTasksAcknowledgeNeedsIDsOrAll(t *testing.T) {
	t.Parallel()
	f, env := ackFake(t)
	for name, args := range map[string][]string{
		"neither": {"tasks", "acknowledge"},
		"both":    {"tasks", "acknowledge", "42", "--all"},
	} {
		if r := run(t, env, "", args...); r.code != exitUsage {
			t.Errorf("%s: exit %d, want %d: %s", name, r.code, exitUsage, r.errOut)
		}
	}
	if got := ackPaths(f); len(got) != 0 {
		t.Errorf("a usage error called %v", got)
	}
}

func TestTasksAcknowledgeStopsAtTheFirstError(t *testing.T) {
	t.Parallel()
	f, env := ackFake(t, task43)
	r := run(t, env, "", "tasks", "acknowledge", "42", "43", "44")
	if r.code == 0 {
		t.Fatalf("exit 0, want a failure: %s", r.out)
	}
	if !strings.Contains(r.errOut, "task 43") || !strings.Contains(r.errOut, "The task is not finished") {
		t.Errorf("error does not name the task: %q", r.errOut)
	}
	if r.out != "Acknowledged task #42\n" {
		t.Errorf("output = %q", r.out)
	}
	if got := ackPaths(f); len(got) != 2 {
		t.Errorf("calls = %v, want two: the third task is not tried", got)
	}
}

func TestTasksAcknowledgeJSON(t *testing.T) {
	t.Parallel()
	_, env := ackFake(t)
	var one gen.Task
	if r := run(t, env, "", "tasks", "acknowledge", "42", "-o", "json"); r.code != 0 || json.Unmarshal([]byte(r.out), &one) != nil || one.Number != 42 {
		t.Errorf("one: %q", r.out)
	}
	var two []gen.Task
	if r := run(t, env, "", "tasks", "acknowledge", "42", "43", "-o", "json"); r.code != 0 || json.Unmarshal([]byte(r.out), &two) != nil || len(two) != 2 || two[1].Number != 43 {
		t.Errorf("two: %q", r.out)
	}
}

func doneFake(t *testing.T, total int, items ...gen.InboxDoneItem) map[string]string {
	t.Helper()
	f, srv := newFake(t)
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/inbox/done" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(gen.InboxDoneList{Items: items, Total: total})
		return true
	}
	return envFor(srv)
}

func TestTasksDoneText(t *testing.T) {
	t.Parallel()
	items := []gen.InboxDoneItem{
		{Task: summary(42, task42, "Plan the thing\x1b[2J"), ProjectName: "shop-api", DoneAt: created},
		{Task: summary(41, uuid.New(), "Older"), ProjectName: "Blog", DoneAt: created.Add(-1)},
	}
	env := doneFake(t, 2, items...)
	r := run(t, env, "", "tasks", "done")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	lines := strings.Split(strings.TrimSpace(r.out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "NUMBER") || !strings.Contains(lines[1], "#42") || !strings.Contains(lines[1], "shop-api") || !strings.Contains(lines[1], "2026-12-19T10:00:00Z") {
		t.Errorf("output:\n%s", r.out)
	}
	if strings.Contains(r.out, "\x1b") || strings.Contains(r.out, "finished tasks in all") {
		t.Errorf("output:\n%q", r.out)
	}
}

func TestTasksDoneNotesTheTotalWhenLimitCutsTheList(t *testing.T) {
	t.Parallel()
	items := []gen.InboxDoneItem{
		{Task: summary(42, task42, "One"), ProjectName: "shop-api", DoneAt: created},
		{Task: summary(41, uuid.New(), "Two"), ProjectName: "shop-api", DoneAt: created},
	}
	env := doneFake(t, 7, items...)
	r := run(t, env, "", "tasks", "done", "--limit", "2")
	if r.code != 0 || !strings.Contains(r.out, "7 finished tasks in all; showing 2") {
		t.Errorf("exit %d output:\n%s", r.code, r.out)
	}
	if r := run(t, env, "", "tasks", "done", "--limit", "0"); r.code != exitUsage {
		t.Errorf("--limit 0: exit %d", r.code)
	}
}

func TestTasksDoneJSON(t *testing.T) {
	t.Parallel()
	env := doneFake(t, 3, gen.InboxDoneItem{Task: summary(42, task42, "One"), ProjectName: "shop-api", DoneAt: created})
	var list gen.InboxDoneList
	if r := run(t, env, "", "tasks", "done", "-o", "json"); r.code != 0 || json.Unmarshal([]byte(r.out), &list) != nil || list.Total != 3 || len(list.Items) != 1 || list.Items[0].Task.Number != 42 {
		t.Errorf("json: %q", r.out)
	}
}

func TestTasksDoneEmpty(t *testing.T) {
	t.Parallel()
	env := doneFake(t, 0)
	if r := run(t, env, "", "tasks", "done"); r.code != 0 || !strings.Contains(r.out, "No finished tasks") {
		t.Errorf("text: %d %q", r.code, r.out)
	}
	r := run(t, env, "", "tasks", "done", "-o", "json")
	var raw map[string]json.RawMessage
	if r.code != 0 || json.Unmarshal([]byte(r.out), &raw) != nil || string(raw["items"]) != "[]" {
		t.Errorf("json: %q", r.out)
	}
}

func TestInitiativesRetryTurn(t *testing.T) {
	f, srv := initiativeFake(t, 9)
	r := run(t, envFor(srv), "", "initiatives", "retry-turn", "#7")
	if r.code != 0 || !strings.Contains(r.out, "Retried the turn of initiative #7") {
		t.Fatalf("exit %d: %s%s", r.code, r.out, r.errOut)
	}
	if req := f.last(); req.Method != http.MethodPost || req.URL.Path != "/v1/initiatives/"+initiative7.String()+"/retry-turn" {
		t.Errorf("request %s %s", req.Method, req.URL.Path)
	}
	var in gen.Initiative
	if r := run(t, envFor(srv), "", "initiatives", "retry-turn", "7", "-o", "json"); json.Unmarshal([]byte(r.out), &in) != nil || in.Number != 7 {
		t.Errorf("json output: %q", r.out)
	}
}

func TestInitiativesRetryTurnShowsTheConflictUnchanged(t *testing.T) {
	f, srv := initiativeFake(t, 9)
	prev := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/retry-turn") {
			writeProblem(w, http.StatusConflict, gen.Conflict, "The newest turn did not fail")
			return true
		}
		return prev(w, r)
	}
	r := run(t, envFor(srv), "", "initiatives", "retry-turn", "7")
	if r.code == 0 || !strings.Contains(r.errOut, "The newest turn did not fail") {
		t.Errorf("exit %d: %q", r.code, r.errOut)
	}
}
