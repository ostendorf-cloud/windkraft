// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

const secret = "wkp_" + "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNO12"

var (
	shopID  = uuid.MustParse("0192f0a0-0000-7000-8000-000000000010")
	blogID  = uuid.MustParse("0192f0a0-0000-7000-8000-000000000011")
	task42  = uuid.MustParse("0192f0a0-0000-7000-8000-000000000042")
	created = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
)

// fakeServer answers the calls the commands make and records them.
type fakeServer struct {
	t        *testing.T
	mu       sync.Mutex
	requests []*http.Request
	bodies   []string
	// answer replaces the answer of a path, for the tests of failures.
	answer func(w http.ResponseWriter, r *http.Request) bool
	// projects is the list the server returns.
	projects []gen.Project
	// tasks is every task, newest first. The server pages by 3 to prove the client follows the cursor.
	tasks []gen.TaskSummary
	// noSearch makes the server ignore q, like one older than the search.
	noSearch bool
	// edit changes every full task the server returns, for the tests that need a request or an attention reason.
	edit func(*gen.Task)
	// comments and inbox are paged by 2.
	comments []gen.Comment
	inbox    []gen.InboxItem
	// runners is paged by 2.
	runners []gen.Runner
}

func project(id uuid.UUID, name string) gen.Project {
	return gen.Project{Id: id, Name: name, RepositoryUrl: "git@github.com:example/" + name + ".git", DefaultBranch: "main", RunnerIds: []uuid.UUID{}}
}

func summary(n int, id uuid.UUID, title string) gen.TaskSummary {
	return gen.TaskSummary{
		Id: id, Number: n, ProjectId: shopID, Title: title, Priority: gen.PriorityNormal,
		State: gen.TaskStateNew, CreatedBy: "user", UpdatedAt: created,
	}
}

func newFake(t *testing.T) (*fakeServer, *httptest.Server) {
	t.Helper()
	f := &fakeServer{t: t, projects: []gen.Project{project(shopID, "shop-api"), project(blogID, "Blog")}}
	for n := 50; n >= 1; n-- {
		id := uuid.MustParse("0192f0a0-0000-7000-8000-" + strings.Repeat("0", 6) + pad(n))
		if n == 42 {
			id = task42
		}
		f.tasks = append(f.tasks, summary(n, id, "Task "+pad(n)))
	}
	// Another process on the host can call a loopback port that the fake got.
	// Only the client of this test knows the prefix, so the fake records no other request.
	prefix := "/fake-" + uuid.NewString()
	api := http.StripPrefix(prefix, http.HandlerFunc(f.serve))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, prefix+"/") {
			// No other header: Authorization can hold a token.
			t.Logf("fake server: rejected stray request %s %q, User-Agent %q", r.Method, r.URL.Path, r.UserAgent())
			http.NotFound(w, r)
			return
		}
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	srv.URL += prefix
	return f, srv
}

func TestFakeServerRejectsStrayRequests(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)

	// Another run of these tests sends the same token, to the port without the prefix.
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+srv.Listener.Addr().String()+"/v1/projects", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusNotFound || f.count() != 0 {
		t.Fatalf("stray request: status %d, %d requests recorded, want 404 and 0", res.StatusCode, f.count())
	}

	if got := run(t, envFor(srv), "", "projects", "list"); got.code != 0 || f.count() == 0 {
		t.Fatalf("projects list: exit %d, %d requests recorded, stderr %q", got.code, f.count(), got.errOut)
	}
}

func pad(n int) string { return fmt.Sprintf("%06d", n) }

func (f *fakeServer) last() *http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		f.t.Fatal("the server saw no request")
	}
	return f.requests[len(f.requests)-1]
}

func (f *fakeServer) lastBody() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies[len(f.bodies)-1]
}

func (f *fakeServer) serve(w http.ResponseWriter, r *http.Request) {
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, r)
	f.bodies = append(f.bodies, buf.String())
	f.mu.Unlock()
	r.Body = nil

	if r.Header.Get("Authorization") != "Bearer "+secret {
		writeProblem(w, http.StatusUnauthorized, gen.Unauthenticated, "Sign in to use the API")
		return
	}
	if f.answer != nil && f.answer(w, r) {
		return
	}
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/workflows":
		reply(http.StatusOK, gen.WorkflowList{Items: []gen.Workflow{{Id: workflowID, Name: "Concept"}}})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/projects":
		reply(http.StatusOK, gen.ProjectList{Items: f.projects})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/tasks":
		q := r.URL.Query()
		tasks := f.tasks
		if words := q.Get("q"); isNumber(words) && !f.noSearch {
			tasks = search(tasks, words)
		}
		start := 0
		if c := q.Get("cursor"); c != "" {
			for i, t := range tasks {
				if t.Id.String() == c {
					start = i + 1
				}
			}
		}
		limit := min(3, len(tasks)-start)
		page := gen.TaskList{Items: tasks[start : start+limit]}
		if start+limit < len(tasks) {
			next := tasks[start+limit-1].Id.String()
			page.NextCursor = &next
		}
		reply(http.StatusOK, page)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/tasks/similar":
		items := []gen.SimilarTask{}
		if r.URL.Query().Get("title") == "Add cursor pagination" {
			items = append(items, gen.SimilarTask{Number: 922, Title: "Add cursor\x1b[31m pagination", State: gen.TaskStateBacklog})
		}
		reply(http.StatusOK, gen.SimilarTaskList{Items: items})
	case f.steer(w, r, buf.Bytes(), reply):
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/tasks/"):
		id, err := uuid.Parse(strings.TrimPrefix(r.URL.Path, "/v1/tasks/"))
		if err != nil {
			writeProblem(w, http.StatusBadRequest, gen.ValidationFailed, "bad id")
			return
		}
		for _, t := range f.tasks {
			if t.Id == id {
				reply(http.StatusOK, f.full(t))
				return
			}
		}
		writeProblem(w, http.StatusNotFound, gen.NotFound, "The resource does not exist")
	case r.Method == http.MethodPost && r.URL.Path == "/v1/tasks":
		var in gen.TaskCreate
		if err := json.Unmarshal(buf.Bytes(), &in); err != nil {
			writeProblem(w, http.StatusBadRequest, gen.ValidationFailed, "bad body")
			return
		}
		t := f.full(summary(51, uuid.MustParse("0192f0a0-0000-7000-8000-000000000051"), in.Title))
		t.ProjectId = in.ProjectId
		if in.Description != nil {
			t.Description = *in.Description
		}
		if in.Priority != nil {
			t.Priority = *in.Priority
		}
		if in.State != nil && *in.State == "backlog" {
			t.State = gen.TaskStateBacklog
		}
		reply(http.StatusCreated, t)
	default:
		writeProblem(w, http.StatusNotFound, gen.NotFound, "The resource does not exist")
	}
}

func isNumber(words string) bool {
	_, err := strconv.Atoi(words)
	return err == nil
}

// search answers a number like the server: the task with that number first,
// then the tasks with the digits in their title. Other words find every task.
func search(tasks []gen.TaskSummary, words string) []gen.TaskSummary {
	found, byTitle := []gen.TaskSummary{}, []gen.TaskSummary{}
	for _, t := range tasks {
		switch {
		case strconv.Itoa(t.Number) == words:
			found = append(found, t)
		case strings.Contains(t.Title, words):
			byTitle = append(byTitle, t)
		}
	}
	return append(found, byTitle...)
}

func (f *fakeServer) full(s gen.TaskSummary) gen.Task {
	t := f.fullTask(s)
	if f.edit != nil {
		f.edit(&t)
	}
	return t
}

func (f *fakeServer) fullTask(s gen.TaskSummary) gen.Task {
	return gen.Task{
		Id: s.Id, Number: s.Number, ProjectId: s.ProjectId, Title: s.Title, Priority: s.Priority, State: s.State,
		CreatedBy: s.CreatedBy, UpdatedAt: s.UpdatedAt, CreatedAt: created, Actions: []gen.TaskAction{}, AskLevel: gen.OwnerDecisions,
		Description: "Body of " + s.Title + "\x1b[31m red",
	}
}

func writeProblem(w http.ResponseWriter, status int, code gen.ErrorCode, title string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(gen.Problem{Type: "about:blank", Title: title, Status: status, Code: code})
}

type result struct {
	code        int
	out, errOut string
}

// run executes the command with the environment given and returns what it printed.
func run(t *testing.T, env map[string]string, stdin string, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	// A test without a config directory of its own gets an empty one, so no
	// context of this machine reaches it.
	empty := t.TempDir()
	lookup := func(k string) (string, bool) {
		v, ok := env[k]
		if !ok && k == "XDG_CONFIG_HOME" {
			return empty, true
		}
		return v, ok
	}
	code := execute(t.Context(), args, strings.NewReader(stdin), &out, &errOut, lookup)
	return result{code, out.String(), errOut.String()}
}

func tokenFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("write the token file: %v", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	return path
}

func envFor(srv *httptest.Server) map[string]string {
	return map[string]string{"WINDKRAFT_SERVER": srv.URL, "WINDKRAFT_TOKEN": secret}
}

func TestVersion(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"--version"}, {"version"}} {
		r := run(t, nil, "", args...)
		if r.code != 0 || r.out != "windkraft dev (unknown)\n" {
			t.Errorf("%v = %d %q %q", args, r.code, r.out, r.errOut)
		}
	}
}

func TestSettings(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	good := tokenFile(t, secret+"\n", 0o600)
	otherToken := tokenFile(t, "wkp_not_the_right_one\n", 0o600)

	tests := []struct {
		name     string
		env      map[string]string
		args     []string
		wantCode int
		wantErr  string
	}{
		{"token in the environment", envFor(srv), nil, 0, ""},
		{"token file by flag", map[string]string{"WINDKRAFT_SERVER": srv.URL}, []string{"--token-file", good}, 0, ""},
		{"token file by environment", map[string]string{"WINDKRAFT_SERVER": srv.URL, "WINDKRAFT_TOKEN_FILE": good}, nil, 0, ""},
		{"flag file wins over environment file", map[string]string{"WINDKRAFT_SERVER": srv.URL, "WINDKRAFT_TOKEN_FILE": otherToken}, []string{"--token-file", good}, 0, ""},
		{"file wins over the variable", map[string]string{"WINDKRAFT_SERVER": srv.URL, "WINDKRAFT_TOKEN": "wkp_wrong", "WINDKRAFT_TOKEN_FILE": good}, nil, 0, ""},
		{"server flag wins over environment", map[string]string{"WINDKRAFT_SERVER": "http://127.0.0.1:1", "WINDKRAFT_TOKEN": secret}, []string{"--server", srv.URL}, 0, ""},
		{"no server", map[string]string{"WINDKRAFT_TOKEN": secret}, nil, exitUsage, "no server configured: run \"windkraft context create"},
		{"no token", map[string]string{"WINDKRAFT_SERVER": srv.URL}, nil, exitUsage, "no token configured: run \"windkraft context create"},
		{"server over http", map[string]string{"WINDKRAFT_SERVER": "http://api.example.com", "WINDKRAFT_TOKEN": secret}, nil, exitUsage, "must use https"},
		{"server with user info", map[string]string{"WINDKRAFT_SERVER": "https://u:p@api.example.com", "WINDKRAFT_TOKEN": secret}, nil, exitUsage, "no user info"}, //nolint:gosec // A test value.
		{"server is no url", map[string]string{"WINDKRAFT_SERVER": "api.example.com", "WINDKRAFT_TOKEN": secret}, nil, exitUsage, "not a valid URL"},
		{"token with a space", map[string]string{"WINDKRAFT_SERVER": srv.URL, "WINDKRAFT_TOKEN": "wkp_a b"}, nil, exitUsage, "white space"},
		{"missing file", map[string]string{"WINDKRAFT_SERVER": srv.URL}, []string{"--token-file", filepath.Join(t.TempDir(), "nope")}, exitUsage, "read the token file"},
		{"empty file", map[string]string{"WINDKRAFT_SERVER": srv.URL}, []string{"--token-file", tokenFile(t, "\n", 0o600)}, exitUsage, "is empty"},
		{"bad output", envFor(srv), []string{"--output", "yaml"}, exitUsage, "use text or json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := append([]string{"projects", "list"}, tt.args...)
			r := run(t, tt.env, "", args...)
			if r.code != tt.wantCode || !strings.Contains(r.errOut, tt.wantErr) {
				t.Errorf("code = %d, stderr = %q; want %d with %q", r.code, r.errOut, tt.wantCode, tt.wantErr)
			}
			if strings.Contains(r.out+r.errOut, secret) {
				t.Error("the token reached the output")
			}
			if tt.wantCode == 0 && !strings.Contains(r.out, "shop-api") {
				t.Errorf("stdout = %q", r.out)
			}
		})
	}
	if got := f.last().Header.Get("User-Agent"); !strings.HasPrefix(got, "windkraft/") {
		t.Errorf("User-Agent = %q", got)
	}
}

func TestTokenFileOthersCanRead(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix permissions")
	}
	_, srv := newFake(t)
	for _, mode := range []os.FileMode{0o640, 0o604, 0o644, 0o660, 0o666} {
		path := tokenFile(t, secret, mode)
		r := run(t, map[string]string{"WINDKRAFT_SERVER": srv.URL}, "", "projects", "list", "--token-file", path)
		if r.code != exitUsage || !strings.Contains(r.errOut, "chmod 600") {
			t.Errorf("mode %04o = %d %q", mode, r.code, r.errOut)
		}
		if strings.Contains(r.out+r.errOut, secret) {
			t.Errorf("mode %04o: the token reached the output", mode)
		}
	}
	for _, mode := range []os.FileMode{0o600, 0o400} {
		path := tokenFile(t, secret, mode)
		if r := run(t, map[string]string{"WINDKRAFT_SERVER": srv.URL}, "", "projects", "list", "--token-file", path); r.code != 0 {
			t.Errorf("mode %04o = %d %q", mode, r.code, r.errOut)
		}
	}
}

func TestProjectsList(t *testing.T) {
	t.Parallel()
	_, srv := newFake(t)

	r := run(t, envFor(srv), "", "projects", "list")
	if r.code != 0 {
		t.Fatalf("code = %d: %s", r.code, r.errOut)
	}
	for _, want := range []string{"ID", "NAME", shopID.String(), "shop-api", blogID.String(), "Blog"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("output lacks %q:\n%s", want, r.out)
		}
	}

	r = run(t, envFor(srv), "", "projects", "list", "--output", "json")
	var got []gen.Project
	if err := json.Unmarshal([]byte(r.out), &got); err != nil || len(got) != 2 || got[0].Name != "shop-api" {
		t.Errorf("json = %q, %v", r.out, err)
	}
}

func TestProjectsListEmptyJSONIsAnArray(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	f.projects = nil
	r := run(t, envFor(srv), "", "projects", "list", "-o", "json")
	if strings.TrimSpace(r.out) != "[]" {
		t.Errorf("json = %q", r.out)
	}
}

func TestTasksCreate(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(file, []byte("## Plan\n\nDo it.\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name  string
		stdin string
		args  []string
		check func(t *testing.T, in gen.TaskCreate)
	}{
		{"project by name", "", []string{"--project", "shop-api", "--title", "Add paging"}, func(t *testing.T, in gen.TaskCreate) {
			if in.ProjectId != shopID || in.Title != "Add paging" || in.Description != nil || in.Priority != nil || in.State != nil {
				t.Errorf("body = %+v", in)
			}
		}},
		{"project by name without case", "", []string{"--project", "BLOG", "--title", "x"}, func(t *testing.T, in gen.TaskCreate) {
			if in.ProjectId != blogID {
				t.Errorf("project = %s", in.ProjectId)
			}
		}},
		{"project by id", "", []string{"--project", shopID.String(), "--title", "x"}, func(t *testing.T, in gen.TaskCreate) {
			if in.ProjectId != shopID {
				t.Errorf("project = %s", in.ProjectId)
			}
		}},
		{"description", "", []string{"--project", "shop-api", "--title", "x", "--description", "Some *text*"}, func(t *testing.T, in gen.TaskCreate) {
			if in.Description == nil || *in.Description != "Some *text*" {
				t.Errorf("description = %v", in.Description)
			}
		}},
		{"description file", "", []string{"--project", "shop-api", "--title", "x", "--description-file", file}, func(t *testing.T, in gen.TaskCreate) {
			if in.Description == nil || *in.Description != "## Plan\n\nDo it." {
				t.Errorf("description = %v", in.Description)
			}
		}},
		{"description from stdin", "From the pipe\n", []string{"--project", "shop-api", "--title", "x", "--description-file", "-"}, func(t *testing.T, in gen.TaskCreate) {
			if in.Description == nil || *in.Description != "From the pipe" {
				t.Errorf("description = %v", in.Description)
			}
		}},
		{"priority and backlog", "", []string{"--project", "shop-api", "--title", "  x  ", "--priority", "High", "--backlog"}, func(t *testing.T, in gen.TaskCreate) {
			if in.Priority == nil || *in.Priority != gen.PriorityHigh || in.State == nil || *in.State != "backlog" || in.Title != "x" {
				t.Errorf("body = %+v", in)
			}
		}},
		{"workflow by name", "", []string{"--project", "shop-api", "--title", "x", "--workflow", "Concept"}, func(t *testing.T, in gen.TaskCreate) {
			if in.WorkflowId == nil || *in.WorkflowId != workflowID {
				t.Errorf("workflow = %v", in.WorkflowId)
			}
		}},
		{"workflow by id", "", []string{"--project", "shop-api", "--title", "x", "--workflow", blogID.String()}, func(t *testing.T, in gen.TaskCreate) {
			if in.WorkflowId == nil || *in.WorkflowId != blogID {
				t.Errorf("workflow = %v", in.WorkflowId)
			}
		}},
		{"no workflow leaves it to the project", "", []string{"--project", "shop-api", "--title", "x"}, func(t *testing.T, in gen.TaskCreate) {
			if in.WorkflowId != nil {
				t.Errorf("workflow = %v", *in.WorkflowId)
			}
		}},
		{"ask level", "", []string{"--project", "shop-api", "--title", "x", "--ask-level", "Owner_Decisions"}, func(t *testing.T, in gen.TaskCreate) {
			if in.AskLevel == nil || *in.AskLevel != gen.OwnerDecisions {
				t.Errorf("body = %+v", in)
			}
		}},
		{"no ask level leaves it to the project", "", []string{"--project", "shop-api", "--title", "x"}, func(t *testing.T, in gen.TaskCreate) {
			if in.AskLevel != nil {
				t.Errorf("ask level = %v", *in.AskLevel)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := run(t, envFor(srv), tt.stdin, append([]string{"tasks", "create"}, tt.args...)...)
			if r.code != 0 {
				t.Fatalf("code = %d: %s", r.code, r.errOut)
			}
			if !strings.Contains(r.out, "Created task #51") || !strings.Contains(r.out, "0192f0a0-0000-7000-8000-000000000051") {
				t.Errorf("output = %q", r.out)
			}
			var in gen.TaskCreate
			if err := json.Unmarshal([]byte(f.lastBody()), &in); err != nil {
				t.Fatalf("body %q: %v", f.lastBody(), err)
			}
			tt.check(t, in)
			if r := f.last(); r.Method != http.MethodPost || r.URL.Path != "/v1/tasks" || r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("request = %s %s %s", r.Method, r.URL.Path, r.Header.Get("Content-Type"))
			}
		})
	}
}

func TestTasksCreateJSON(t *testing.T) {
	t.Parallel()
	_, srv := newFake(t)
	r := run(t, envFor(srv), "", "tasks", "create", "--project", "shop-api", "--title", "x", "--output", "json")
	var task gen.Task
	if err := json.Unmarshal([]byte(r.out), &task); err != nil || task.Number != 51 || task.State != gen.TaskStateNew {
		t.Errorf("json = %q, %v", r.out, err)
	}
	if strings.Count(r.out, "\n") < 2 || strings.Contains(r.out, "Created task") {
		t.Errorf("json output holds text: %q", r.out)
	}
}

func TestTasksCreateRefusals(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	f.projects = append(f.projects, project(uuid.MustParse("0192f0a0-0000-7000-8000-000000000012"), "shop-api"))
	long := strings.Repeat("a", cli.MaxDescription+1)

	tests := []struct {
		name    string
		stdin   string
		args    []string
		code    int
		wantErr string
		calls   bool
	}{
		{"no project", "", []string{"--title", "x"}, exitUsage, "--project is required", false},
		{"no title", "", []string{"--project", "Blog"}, exitUsage, "--title is required", false},
		{"blank title", "", []string{"--project", "Blog", "--title", "  "}, exitUsage, "--title is required", false},
		{"bad priority", "", []string{"--project", "Blog", "--title", "x", "--priority", "asap"}, exitUsage, "use urgent, high, normal or low", false},
		{"bad ask level", "", []string{"--project", "Blog", "--title", "x", "--ask-level", "sometimes"}, exitUsage, "use everything or owner_decisions", false},
		{"both descriptions", "", []string{"--project", "Blog", "--title", "x", "--description", "a", "--description-file", "-"}, exitUsage, "not both", false},
		{"description too long", "", []string{"--project", "Blog", "--title", "x", "--description", long}, exitUsage, "more than 100000", false},
		{"stdin too long", long, []string{"--project", "Blog", "--title", "x", "--description-file", "-"}, exitUsage, "more than 100000", false},
		{"missing description file", "", []string{"--project", "Blog", "--title", "x", "--description-file", "/nonexistent/plan.md"}, exitFailed, "read the description file", false},
		{"unknown project", "", []string{"--project", "nope", "--title", "x"}, exitFailed, `no project named "nope"`, true},
		{"unknown project id", "", []string{"--project", uuid.NewString(), "--title", "x"}, exitFailed, "no project with the ID", true},
		{"ambiguous project", "", []string{"--project", "shop-api", "--title", "x"}, exitFailed, "use the ID", true},
		{"unknown flag", "", []string{"--project", "Blog", "--title", "x", "--token", secret}, exitUsage, "unknown flag", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(f.requests)
			r := run(t, envFor(srv), tt.stdin, append([]string{"tasks", "create"}, tt.args...)...)
			if r.code != tt.code || !strings.Contains(r.errOut, tt.wantErr) {
				t.Errorf("code = %d, stderr = %q; want %d with %q", r.code, r.errOut, tt.code, tt.wantErr)
			}
			for _, b := range f.bodies[before:] {
				if b != "" {
					t.Errorf("the server received a body: %q", b)
				}
			}
			if tt.calls == (len(f.requests) == before) {
				t.Errorf("calls to the server = %d, want some: %v", len(f.requests)-before, tt.calls)
			}
			if strings.Contains(r.out+r.errOut, secret) {
				t.Error("the token reached the output")
			}
		})
	}
}

func TestTasksList(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)

	t.Run("follows the cursor up to the limit", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "list", "--limit", "7", "-o", "json")
		var got []gen.TaskSummary
		if err := json.Unmarshal([]byte(r.out), &got); err != nil || len(got) != 7 {
			t.Fatalf("json = %q, %v", r.out, err)
		}
		if got[0].Number != 50 || got[6].Number != 44 {
			t.Errorf("numbers %d..%d, want 50..44", got[0].Number, got[6].Number)
		}
	})
	t.Run("text", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "list", "--limit", "2")
		if r.code != 0 || !strings.Contains(r.out, "NUMBER") || !strings.Contains(r.out, "#50") || !strings.Contains(r.out, "Task 000049") || strings.Contains(r.out, "#48") {
			t.Errorf("output = %q", r.out)
		}
	})
	t.Run("filters", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "list", "--project", "shop-api", "--state", "new,active", "--limit", "1")
		if r.code != 0 {
			t.Fatalf("code = %d: %s", r.code, r.errOut)
		}
		q := f.last().URL.Query()
		if q.Get("project_id") != shopID.String() || q.Get("state") != "new,active" || q.Get("limit") != "1" {
			t.Errorf("query = %v", q)
		}
	})
	t.Run("search", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "list", "--search", "login #42", "--limit", "5")
		if r.code != 0 {
			t.Fatalf("code = %d: %s", r.code, r.errOut)
		}
		// Every page asks for the same words.
		q := f.last().URL.Query()
		if q.Get("q") != "login #42" || q.Get("cursor") == "" {
			t.Errorf("query = %v", q)
		}
	})
	t.Run("search with attention", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "list", "--attention", "--search", "login")
		if r.code != exitUsage || !strings.Contains(r.errOut, "--search") {
			t.Errorf("code = %d: %s", r.code, r.errOut)
		}
	})
	t.Run("a repeated state flag", func(t *testing.T) {
		run(t, envFor(srv), "", "tasks", "list", "--state", "done", "--state", "canceled", "--limit", "1")
		if got := f.last().URL.Query().Get("state"); got != "done,canceled" {
			t.Errorf("state = %q", got)
		}
	})
	t.Run("step statuses", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "list", "--step-status", "running,checking", "--limit", "1")
		if got := f.last().URL.Query().Get("step_status"); r.code != 0 || got != "running,checking" {
			t.Errorf("code = %d, step_status = %q: %s", r.code, got, r.errOut)
		}
	})
	t.Run("empty", func(t *testing.T) {
		f2, srv2 := newFake(t)
		f2.tasks = nil
		r := run(t, envFor(srv2), "", "tasks", "list", "-o", "json")
		if strings.TrimSpace(r.out) != "[]" {
			t.Errorf("json = %q", r.out)
		}
	})
	for name, args := range map[string][]string{
		"bad state":                  {"--state", "waiting"},
		"bad step status":            {"--step-status", "busy"},
		"step status with attention": {"--step-status", "running", "--attention"},
		"zero limit":                 {"--limit", "0"},
	} {
		t.Run(name, func(t *testing.T) {
			if r := run(t, envFor(srv), "", append([]string{"tasks", "list"}, args...)...); r.code != exitUsage {
				t.Errorf("code = %d: %s", r.code, r.errOut)
			}
		})
	}
}

func TestTasksShowNamesAWaitingCheck(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	until := time.Date(2026, 12, 22, 12, 10, 0, 0, time.FixedZone("", 3600))
	f.edit = func(task *gen.Task) { task.CheckLimitedUntil = &until }

	r := run(t, envFor(srv), "", "tasks", "show", "42")
	if r.code != 0 || !strings.Contains(r.out, "check waits:") || !strings.Contains(r.out, "for the API limit of GitHub until 2026-12-22T11:10:00Z") {
		t.Errorf("show = %d:\n%s%s", r.code, r.out, r.errOut)
	}
}

func TestTasksShowNamesAHeldMerge(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	since := time.Date(2026, 12, 22, 12, 10, 0, 0, time.FixedZone("", 3600))
	f.edit = func(task *gen.Task) { task.MergeHeldSince = &since }

	r := run(t, envFor(srv), "", "tasks", "show", "42")
	if r.code != 0 || !strings.Contains(r.out, "merge held:") || !strings.Contains(r.out, "since 2026-12-22T11:10:00Z, the default branch is red") {
		t.Errorf("show = %d:\n%s%s", r.code, r.out, r.errOut)
	}
}

func TestTasksShowSaysWhyATaskWaits(t *testing.T) {
	t.Parallel()
	runner := "build\nhost"
	slot, limit, dependency := "no_slot", "limit_pause", "dependency"
	for name, tt := range map[string]struct {
		edit func(task *gen.Task)
		want string
	}{
		"on its runner":    {func(task *gen.Task) { task.WaitingReason, task.RunnerName = &slot, &runner }, "a free slot on build host\n"},
		"without a runner": {func(task *gen.Task) { task.WaitingReason = &slot }, "a free slot\n"},
		"with unpushed work": {func(task *gen.Task) {
			task.WaitingReason, task.RunnerName, task.WaitsWithUnpushedWork = &slot, &runner, true
		}, "a free slot on build host (stays: the last run may have left work that is not pushed)\n"},
		"another reason":  {func(task *gen.Task) { task.WaitingReason, task.RunnerName = &limit, &runner }, "limit_pause on build host\n"},
		"a dependency":    {func(task *gen.Task) { task.WaitingReason = &dependency }, ""},
		"a paused runner": {func(task *gen.Task) { task.WaitingReason, task.WaitsForPausedRunner = &slot, true }, "a runner that is paused or outside its hours\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, srv := newFake(t)
			f.edit = tt.edit
			r := run(t, envFor(srv), "", "tasks", "show", "42")
			var rows []string
			for line := range strings.Lines(r.out) {
				if rest, ok := strings.CutPrefix(line, "waiting for:"); ok {
					rows = append(rows, strings.TrimLeft(rest, " "))
				}
			}
			if got := strings.Join(rows, ""); r.code != 0 || got != tt.want {
				t.Errorf("show = %d, waiting for %q, want %q:\n%s", r.code, got, tt.want, r.errOut)
			}
		})
	}
}

func TestTasksShow(t *testing.T) {
	t.Parallel()
	_, srv := newFake(t)

	for _, ref := range []string{task42.String(), "42", "#42"} {
		r := run(t, envFor(srv), "", "tasks", "show", ref)
		if r.code != 0 {
			t.Fatalf("show %s = %d: %s", ref, r.code, r.errOut)
		}
		for _, want := range []string{"#42  Task 000042", task42.String(), "state:", "new", "ask level:", "owner_decisions", "Body of Task 000042"} {
			if !strings.Contains(r.out, want) {
				t.Errorf("show %s lacks %q:\n%s", ref, want, r.out)
			}
		}
		if strings.Contains(r.out, "\x1b") {
			t.Errorf("show %s printed an escape character", ref)
		}
	}

	r := run(t, envFor(srv), "", "tasks", "show", "42", "--output", "json")
	var task gen.Task
	if err := json.Unmarshal([]byte(r.out), &task); err != nil || task.Id != task42 {
		t.Errorf("json = %q, %v", r.out, err)
	}

	for name, tt := range map[string]struct {
		ref, want string
	}{
		"unknown number": {"999", "no task with the number 999"},
		"not a number":   {"abc", "neither a task ID nor a task number"},
		"zero":           {"0", "neither a task ID nor a task number"},
		"unknown id":     {uuid.NewString(), "404 not_found"},
	} {
		r := run(t, envFor(srv), "", "tasks", "show", tt.ref)
		if r.code != exitFailed || !strings.Contains(r.errOut, tt.want) {
			t.Errorf("%s = %d %q", name, r.code, r.errOut)
		}
	}
	if r := run(t, envFor(srv), "", "tasks", "show"); r.code != exitUsage {
		t.Errorf("no argument = %d", r.code)
	}
}

func TestTasksShowFindsAnOldTaskWithOneListRequest(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)

	r := run(t, envFor(srv), "", "tasks", "show", "1")
	if r.code != 0 || !strings.Contains(r.out, "#1  Task 000001") {
		t.Fatalf("show = %d:\n%s%s", r.code, r.out, r.errOut)
	}
	var got []string
	for _, req := range f.requests {
		got = append(got, req.Method+" "+req.URL.Path+" q="+req.URL.Query().Get("q"))
	}
	want := []string{"GET /v1/tasks q=1", "GET /v1/tasks/" + f.tasks[len(f.tasks)-1].Id.String() + " q="}
	if !slices.Equal(got, want) {
		t.Errorf("requests = %q, want %q", got, want)
	}
}

func TestTasksShowFindsAnOldTaskOnAServerWithoutTheSearch(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	f.noSearch = true

	r := run(t, envFor(srv), "", "tasks", "show", "1")
	if r.code != 0 || !strings.Contains(r.out, "#1  Task 000001") {
		t.Errorf("show = %d:\n%s%s", r.code, r.out, r.errOut)
	}
}

func TestTasksShowPassesOverATaskThatOnlyNamesTheNumber(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	f.tasks = []gen.TaskSummary{summary(42, task42, "Follow up on 999")}

	r := run(t, envFor(srv), "", "tasks", "show", "999")
	if r.code != exitFailed || !strings.Contains(r.errOut, "no task with the number 999") {
		t.Errorf("show = %d:\n%s%s", r.code, r.out, r.errOut)
	}
}

func TestServerErrors(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)

	t.Run("unauthenticated", func(t *testing.T) {
		env := envFor(srv)
		env["WINDKRAFT_TOKEN"] = "wkp_revoked"
		r := run(t, env, "", "tasks", "list")
		if r.code != exitFailed || !strings.Contains(r.errOut, "401 unauthenticated") || !strings.Contains(r.errOut, "expired or revoked") {
			t.Errorf("code = %d, stderr = %q", r.code, r.errOut)
		}
		if strings.Contains(r.out+r.errOut, "wkp_revoked") {
			t.Error("the token reached the output")
		}
	})
	t.Run("problem with fields", func(t *testing.T) {
		f.answer = func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method != http.MethodPost {
				return false
			}
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusBadRequest)
			detail := "Check the title."
			_ = json.NewEncoder(w).Encode(gen.Problem{
				Type: "about:blank", Title: "The request is not valid", Status: 400, Code: gen.ValidationFailed, Detail: &detail,
				Errors: &[]gen.FieldError{{Field: "title", Code: gen.TooLong}},
			})
			return true
		}
		defer func() { f.answer = nil }()
		r := run(t, envFor(srv), "", "tasks", "create", "--project", "Blog", "--title", "x")
		for _, want := range []string{"400 validation_failed", "The request is not valid", "Check the title.", "title: too_long"} {
			if !strings.Contains(r.errOut, want) {
				t.Errorf("stderr lacks %q: %q", want, r.errOut)
			}
		}
	})
	t.Run("an answer that is no problem", func(t *testing.T) {
		f.answer = func(w http.ResponseWriter, _ *http.Request) bool {
			http.Error(w, "<html>bad gateway "+secret+"</html>", http.StatusBadGateway)
			return true
		}
		defer func() { f.answer = nil }()
		r := run(t, envFor(srv), "", "projects", "list")
		if r.code != exitFailed || !strings.Contains(r.errOut, "502") || strings.Contains(r.errOut, "html") {
			t.Errorf("code = %d, stderr = %q", r.code, r.errOut)
		}
	})
	t.Run("an answer that is no JSON", func(t *testing.T) {
		f.answer = func(w http.ResponseWriter, _ *http.Request) bool {
			_, _ = w.Write([]byte("not json"))
			return true
		}
		defer func() { f.answer = nil }()
		if r := run(t, envFor(srv), "", "projects", "list"); r.code != exitFailed || !strings.Contains(r.errOut, "not valid") {
			t.Errorf("code = %d, stderr = %q", r.code, r.errOut)
		}
	})
	t.Run("server down", func(t *testing.T) {
		// The server keeps its port, so no other process can answer on it.
		down := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
		t.Cleanup(down.Close)
		r := run(t, envFor(down), "", "projects", "list")
		if r.code != exitFailed || !strings.Contains(r.errOut, "call the server") || strings.Contains(r.errOut, secret) {
			t.Errorf("code = %d, stderr = %q", r.code, r.errOut)
		}
	})
}

// A redirect would carry the token to another host: the client reports it instead.
func TestRedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	var seen bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { seen = true }))
	t.Cleanup(other.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/projects", http.StatusFound)
	}))
	t.Cleanup(srv.Close)

	r := run(t, envFor(srv), "", "projects", "list")
	if r.code != exitFailed || seen {
		t.Errorf("code = %d, the other host saw a request: %v", r.code, seen)
	}
}

func TestTerminalTextIsCleaned(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	f.projects = []gen.Project{project(shopID, "shop\x1b[2Japi\nnext")}
	f.tasks = []gen.TaskSummary{summary(1, task42, "evil\x1b]0;title\x07 \u202etask\r\nrow")}
	f.comments = []gen.Comment{{Id: uuid.New(), TaskId: task42, Kind: gen.CommentKind("comment"), Body: "first\u202e line\n\tsecond\x1b[2J line", CreatedAt: created}}

	for _, args := range [][]string{{"projects", "list"}, {"tasks", "list"}, {"tasks", "show", "1", "--comments"}} {
		r := run(t, envFor(srv), "", args...)
		if r.code != 0 {
			t.Fatalf("%v = %d: %s", args, r.code, r.errOut)
		}
		if strings.ContainsAny(r.out, "\x1b\x07\r\u202e") {
			t.Errorf("%v printed a character that steers the terminal: %q", args, r.out)
		}
		if slices.Contains(args, "--comments") && !strings.Contains(r.out, "first line\n\tsecond[2J line") {
			t.Errorf("the comment lost its lines: %q", r.out)
		}
	}
	// JSON stays exact: it escapes the control characters itself.
	r := run(t, envFor(srv), "", "tasks", "list", "-o", "json")
	if strings.ContainsAny(r.out, "\x1b\x07") {
		t.Errorf("json holds a raw control character: %q", r.out)
	}
}

// The names a person or an agent stored also reach the terminal in errors and in
// the list of the rules.
func TestTerminalTextIsCleanedInErrorsAndRules(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	name := "evil\x1b]0;title\x07\u202ename"
	f.answer = func(rw http.ResponseWriter, r *http.Request) bool {
		var v any
		switch r.URL.Path {
		case "/v1/workflows":
			v = gen.WorkflowList{Items: []gen.Workflow{{Id: workflowID, Name: name}}}
		case "/v1/workflows/" + workflowID.String():
			v = gen.Workflow{Id: workflowID, Name: name}
		case "/v1/orchestrator/rules":
			v = gen.OrchestratorRuleList{Items: []gen.OrchestratorRule{{Id: uuid.New(), ProjectName: &name, Text: "rule"}}}
		default:
			return false
		}
		rw.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(rw).Encode(v)
		return true
	}

	for _, tt := range []struct {
		args []string
		code int
	}{
		{[]string{"workflows", "compare", workflowID.String()}, exitFailed},
		{[]string{"orchestrator", "rules"}, 0},
	} {
		r := run(t, envFor(srv), "", tt.args...)
		out := r.out + r.errOut
		if r.code != tt.code || !strings.Contains(out, "]0;title") {
			t.Errorf("%v = %d: %q", tt.args, r.code, out)
		}
		if strings.ContainsAny(out, "\x1b\x07\u202e") {
			t.Errorf("%v printed a character that steers the terminal: %q", tt.args, out)
		}
	}
}

func TestWrongArgumentsAreAUsageError(t *testing.T) {
	t.Parallel()
	refused := 0
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		for n := range 5 {
			err := cmd.ValidateArgs(slices.Repeat([]string{"x"}, n))
			if err == nil {
				continue
			}
			refused++
			var u usageError
			if !errors.As(err, &u) {
				t.Errorf("%s with %d arguments: %v is no usageError", cmd.CommandPath(), n, err)
			}
		}
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	walk((&app{}).command())
	if refused == 0 {
		t.Error("no command refused its arguments")
	}
	for _, args := range [][]string{{"tasks", "show"}, {"tasks", "show", "a", "b"}, {"runners", "show"}, {"tasks", "list", "a", "b"}} {
		if r := run(t, nil, "", args...); r.code != exitUsage {
			t.Errorf("%v = %d: %s", args, r.code, r.errOut)
		}
	}
}

func TestHelpAndUnknownCommand(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{}, {"tasks"}, {"projects"}, {"--help"}} {
		if r := run(t, nil, "", args...); r.code != 0 || !strings.Contains(r.out, "windkraft") && !strings.Contains(r.out, "Usage") {
			t.Errorf("%v = %d %q", args, r.code, r.out)
		}
	}
	if r := run(t, nil, "", "frobnicate"); r.code != exitUsage {
		t.Errorf("unknown command = %d: %s", r.code, r.errOut)
	}
}

func TestContextEndsTheCall(t *testing.T) {
	t.Parallel()
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-block }))
	t.Cleanup(func() { close(block); srv.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	var out, errOut bytes.Buffer
	env := envFor(srv)
	code := execute(ctx, []string{"projects", "list"}, strings.NewReader(""), &out, &errOut, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if code != exitFailed {
		t.Errorf("code = %d, stderr = %q", code, errOut.String())
	}
}

func TestTasksSimilar(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	r := run(t, envFor(srv), "", "tasks", "similar", "--project", "Blog", "Add cursor pagination")
	if r.code != 0 || !strings.Contains(r.out, "#922") || !strings.Contains(r.out, "backlog") || strings.Contains(r.out, "\x1b") {
		t.Errorf("similar = %d %q %q", r.code, r.out, r.errOut)
	}
	if q := f.last().URL.Query(); q.Get("title") != "Add cursor pagination" || q.Get("project_id") == "" {
		t.Errorf("query = %v", q)
	}
	r = run(t, envFor(srv), "", "tasks", "similar", "Something else")
	if r.code != 0 || r.out != "No open task has a similar title.\n" || f.last().URL.Query().Has("project_id") {
		t.Errorf("similar without a match = %d %q %q", r.code, r.out, r.errOut)
	}
	r = run(t, envFor(srv), "", "tasks", "similar", "--closed", "Something else")
	if r.code != 0 || r.out != "No task has a similar title.\n" || f.last().URL.Query().Get("closed") != "true" {
		t.Errorf("similar with closed = %d %q %q", r.code, r.out, r.errOut)
	}

	r = run(t, envFor(srv), "", "tasks", "similar", "Something else", "--output", "json")
	if r.code != 0 || strings.TrimSpace(r.out) != "[]" {
		t.Errorf("json = %d %q", r.code, r.out)
	}
	if r := run(t, envFor(srv), "", "tasks", "similar"); r.code != exitUsage {
		t.Errorf("without a title = %d %q", r.code, r.errOut)
	}
}

func TestTasksCreateNamesALikelyDuplicate(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	f.edit = func(task *gen.Task) {
		task.LikelyDuplicate = &gen.SimilarTask{Number: 922, Title: "Add cursor pagination", State: gen.TaskStateBacklog}
	}
	r := run(t, envFor(srv), "", "tasks", "create", "--project", "Blog", "--title", "x")
	if r.code != 0 || !strings.Contains(r.out, "Likely duplicate of #922: Add cursor pagination\n") {
		t.Errorf("create = %d %q %q", r.code, r.out, r.errOut)
	}
	r = run(t, envFor(srv), "", "tasks", "create", "--project", "Blog", "--title", "x", "--output", "json")
	if !strings.Contains(r.out, `"likely_duplicate"`) {
		t.Errorf("json = %q", r.out)
	}
}

func TestTasksShowNamesTheHandover(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	labels := []string{"lease:", "last step:", "pushed commit:", "usage:", "rules:", "release url:", "deployment url:"}

	r := run(t, envFor(srv), "", "tasks", "show", "42")
	for _, label := range labels {
		if r.code != 0 || strings.Contains(r.out, label) {
			t.Errorf("show of an empty record = %d, has %q:\n%s%s", r.code, label, r.out, r.errOut)
		}
	}

	lease, commit, revision, release := int64(3), strings.Repeat("ab", 20), 4, "0.9.0"
	releaseURL, deploymentURL := "https://example.com/release", "https://example.com/deployment"
	f.edit = func(task *gen.Task) {
		task.Handover = gen.TaskHandover{
			Lease:        &lease,
			LastStep:     &gen.TaskHandoverStep{Key: "implement", Name: "Implement", FinishedAt: time.Date(2026, 12, 22, 11, 10, 0, 0, time.UTC)},
			PushedCommit: &commit,
			Usage:        &gen.UsageSums{Runs: 2, Requests: 3, CostedRequests: 3, CostUsd: 1.25, RunSeconds: 720},
			Rules:        &gen.TaskHandoverRules{WorkflowRevision: &revision, Release: &release},
			ReleaseUrl:   &releaseURL, DeploymentUrl: &deploymentURL,
		}
	}
	r = run(t, envFor(srv), "", "tasks", "show", "42")
	for _, want := range append(labels,
		"Implement, finished 2026-12-22T11:10:00Z", commit, "about $1.25, run time 12m0s, runs: 2", "revision 4, release 0.9.0", releaseURL, deploymentURL) {
		if r.code != 0 || !strings.Contains(r.out, want) {
			t.Errorf("show = %d, lacks %q:\n%s%s", r.code, want, r.out, r.errOut)
		}
	}
	if strings.Contains(r.out, "estimated by windkraft") {
		t.Errorf("a reported cost is marked as estimated:\n%s", r.out)
	}
	edit := f.edit
	f.edit = func(task *gen.Task) {
		edit(task)
		task.Handover.Usage.EstimatedRequests = 1
	}
	if r = run(t, envFor(srv), "", "tasks", "show", "42"); !strings.Contains(r.out, "about $1.25, estimated by windkraft, run time") {
		t.Errorf("show of an estimated cost = %d:\n%s%s", r.code, r.out, r.errOut)
	}
}

func TestTasksPrintTheWebAddress(t *testing.T) {
	t.Parallel()
	const address = "https://app.example.com/tasks/1"
	for name, tt := range map[string]struct {
		args []string
		line string
	}{
		"create": {[]string{"tasks", "create", "--project", "Blog", "--title", "x"}, "url:   " + address + "\n"},
		"show":   {[]string{"tasks", "show", "42"}, address + "\n"},
	} {
		f, srv := newFake(t)
		if r := run(t, envFor(srv), "", tt.args...); r.code != 0 || strings.Contains(r.out, "url:") {
			t.Errorf("%s without an address = %d %q %q", name, r.code, r.out, r.errOut)
		}
		f.edit = func(task *gen.Task) { task.WebUrl = new(address) }
		r := run(t, envFor(srv), "", tt.args...)
		if r.code != 0 || !strings.Contains(r.out, "url:") || !strings.Contains(r.out, tt.line) {
			t.Errorf("%s = %d %q %q", name, r.code, r.out, r.errOut)
		}
	}
}
