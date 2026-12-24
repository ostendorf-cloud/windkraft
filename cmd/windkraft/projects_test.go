// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

var (
	workflowID  = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000a1")
	oldID       = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000a2")
	laptopID    = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000a3")
	newProjects = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000a4")
)

// projectsAPI answers the calls of the projects commands next to the default fake.
type projectsAPI struct {
	f        *fakeServer
	active   []gen.Project
	archived []gen.Project
}

func (p *projectsAPI) answer(w http.ResponseWriter, r *http.Request) bool {
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch path := r.URL.Path; {
	case path == "/v1/projects" && r.Method == http.MethodGet && r.URL.Query().Get("archived") == "true":
		// The API adds the archived projects to the active ones.
		reply(http.StatusOK, gen.ProjectList{Items: append(append([]gen.Project{}, p.active...), p.archived...)})
	case path == "/v1/projects" && r.Method == http.MethodPost:
		var in gen.ProjectCreate
		_ = json.Unmarshal([]byte(p.f.lastBody()), &in)
		out := project(newProjects, in.Name)
		out.WorkflowId = in.WorkflowId
		reply(http.StatusCreated, out)
	case path == "/v1/projects/"+oldID.String() && r.Method == http.MethodPatch:
		out := project(oldID, "old-shop")
		out.Archived = true
		reply(http.StatusOK, out)
	case path == "/v1/projects/"+shopID.String() && r.Method == http.MethodPatch:
		reply(http.StatusOK, project(shopID, "shop-api"))
	case path == "/v1/projects/"+shopID.String():
		out := project(shopID, "shop-api")
		out.WorkflowId = workflowID
		out.Private = true
		reply(http.StatusOK, out)
	case path == "/v1/workflows":
		reply(http.StatusOK, gen.WorkflowList{Items: []gen.Workflow{{Id: workflowID, Name: "default"}}})
	case path == "/v1/runners":
		reply(http.StatusOK, gen.RunnerList{Items: []gen.Runner{{Id: runnerID, Name: "workstation"}, {Id: laptopID, Name: "laptop"}}})
	default:
		return false
	}
	return true
}

func newProjectsFake(t *testing.T) (*fakeServer, map[string]string) {
	t.Helper()
	f, srv := newFake(t)
	old := project(oldID, "old-shop")
	old.Archived = true
	// The list of the API holds the push rule, which an update of a part of it reads.
	f.projects = slices.Clone(f.projects)
	for i := range f.projects {
		if f.projects[i].Id == shopID {
			f.projects[i].PushRule = gen.PushRule{RequireSignature: true, BlockedPaths: []string{"secrets/"}}
		}
	}
	f.answer = (&projectsAPI{f: f, active: f.projects, archived: []gen.Project{old}}).answer
	return f, envFor(srv)
}

// bodyKeys reads the keys of the JSON body of the last request.
func bodyKeys(t *testing.T, f *fakeServer) (map[string]any, []string) {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(f.lastBody()), &m); err != nil {
		t.Fatalf("body %q: %v", f.lastBody(), err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return m, keys
}

func TestProjectsUpdateSendsOnlyTheFlagsGiven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		args []string
		want map[string]any
	}{
		{"ask level", []string{"--ask-level", "owner_decisions"}, map[string]any{"default_ask_level": "owner_decisions"}},
		{"public again", []string{"--private=false"}, map[string]any{"private": false}},
		{"private", []string{"--private"}, map[string]any{"private": true}},
		{"every runner", []string{"--all-runners"}, map[string]any{"runner_ids": []any{}}},
		{"archive", []string{"--archive"}, map[string]any{"archived": true}},
		{"unarchive", []string{"--unarchive"}, map[string]any{"archived": false}},
		{"sign-off keeps the rest of the rule", []string{"--require-signoff"}, map[string]any{"push_rule": map[string]any{
			"require_signoff": true, "require_signature": true, "blocked_paths": []any{"secrets/"},
		}}},
		{"new blocked paths", []string{"--blocked-path", "*.pem", "--blocked-path", "a,b", "--require-signature=false"}, map[string]any{"push_rule": map[string]any{
			"require_signoff": false, "require_signature": false, "blocked_paths": []any{"*.pem", "a,b"},
		}}},
		{"no blocked paths", []string{"--no-blocked-paths"}, map[string]any{"push_rule": map[string]any{
			"require_signoff": false, "require_signature": true, "blocked_paths": []any{},
		}}},
		{"runners by name", []string{"--runner", "workstation", "--runner", "laptop"}, map[string]any{"runner_ids": []any{runnerID.String(), laptopID.String()}}},
		{"workflow by name", []string{"--workflow", "default"}, map[string]any{"workflow_id": workflowID.String()}},
		{
			"text fields",
			[]string{"--name", "shop", "--repository-url", "git@github.com:example/shop.git", "--default-branch", "trunk"},
			map[string]any{"name": "shop", "repository_url": "git@github.com:example/shop.git", "default_branch": "trunk"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, env := newProjectsFake(t)
			res := run(t, env, "", append([]string{"projects", "update", "shop-api"}, tc.args...)...)
			if res.code != 0 {
				t.Fatalf("code %d: %s", res.code, res.errOut)
			}
			if r := f.last(); r.Method != http.MethodPatch || r.URL.Path != "/v1/projects/"+shopID.String() {
				t.Fatalf("request %s %s", r.Method, r.URL.Path)
			}
			got, keys := bodyKeys(t, f)
			wantKeys := make([]string, 0, len(tc.want))
			for k := range tc.want {
				wantKeys = append(wantKeys, k)
			}
			slices.Sort(wantKeys)
			if !slices.Equal(keys, wantKeys) {
				t.Fatalf("keys %v, want %v", keys, wantKeys)
			}
			for k, v := range tc.want {
				if a, _ := json.Marshal(got[k]); string(a) != mustJSON(t, v) {
					t.Errorf("%s = %s, want %s", k, a, mustJSON(t, v))
				}
			}
		})
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestProjectsUpdateFindsAnArchivedProjectByName(t *testing.T) {
	t.Parallel()
	f, env := newProjectsFake(t)
	res := run(t, env, "", "projects", "update", "old-shop", "--unarchive")
	if res.code != 0 || !strings.Contains(res.out, "old-shop") {
		t.Fatalf("code %d: %s %s", res.code, res.out, res.errOut)
	}
	if r := f.last(); r.URL.Path != "/v1/projects/"+oldID.String() {
		t.Errorf("path %s", r.URL.Path)
	}
}

func TestProjectsUpdateUsageErrors(t *testing.T) {
	t.Parallel()
	f, env := newProjectsFake(t)
	for name, args := range map[string][]string{
		"no flag":               {"projects", "update", "shop-api"},
		"archive and unarchive": {"projects", "update", "shop-api", "--archive", "--unarchive"},
		"runner and all":        {"projects", "update", "shop-api", "--runner", "workstation", "--all-runners"},
		"archive false":         {"projects", "update", "shop-api", "--archive=false"},
		"bad ask level":         {"projects", "update", "shop-api", "--ask-level", "sometimes"},
	} {
		res := run(t, env, "", args...)
		if res.code != exitUsage {
			t.Errorf("%s: code %d, want %d: %s", name, res.code, exitUsage, res.errOut)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.requests {
		if r.Method == http.MethodPatch {
			t.Errorf("a usage error sent %s %s", r.Method, r.URL.Path)
		}
	}
}

func TestProjectsUpdatePrintsTheErrorOfTheServer(t *testing.T) {
	t.Parallel()
	f, env := newProjectsFake(t)
	inner := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPatch {
			writeProblem(w, http.StatusConflict, gen.InvalidState, "A task of the project is open")
			return true
		}
		return inner(w, r)
	}
	res := run(t, env, "", "projects", "update", "shop-api", "--archive")
	if res.code != exitFailed || !strings.Contains(res.errOut, "A task of the project is open") {
		t.Errorf("code %d: %s", res.code, res.errOut)
	}
}

func TestProjectsCreateResolvesNamesAndSendsOnlyTheFieldsGiven(t *testing.T) {
	t.Parallel()
	f, env := newProjectsFake(t)
	res := run(t, env, "", "projects", "create", "demo", "--repository-url", "git@github.com:example/demo.git", "--workflow", "default", "--runner", "laptop")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	if want := "Created project demo (" + newProjects.String() + ")\n"; res.out != want {
		t.Errorf("out %q, want %q", res.out, want)
	}
	got, keys := bodyKeys(t, f)
	if want := []string{"name", "repository_url", "runner_ids", "workflow_id"}; !slices.Equal(keys, want) {
		t.Fatalf("keys %v, want %v", keys, want)
	}
	if got["workflow_id"] != workflowID.String() || mustJSON(t, got["runner_ids"]) != `["`+laptopID.String()+`"]` {
		t.Errorf("body %v", got)
	}

	res = run(t, env, "", "projects", "create", "demo", "--repository-url", "git@github.com:example/demo.git", "--workflow", workflowID.String(),
		"--default-branch", "trunk", "--private", "--ask-level", "owner_decisions")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	_, keys = bodyKeys(t, f)
	if want := []string{"default_ask_level", "default_branch", "name", "private", "repository_url", "workflow_id"}; !slices.Equal(keys, want) {
		t.Errorf("keys %v, want %v", keys, want)
	}
}

func TestProjectsCreateJSONPrintsTheProjectUnchanged(t *testing.T) {
	t.Parallel()
	_, env := newProjectsFake(t)
	res := run(t, env, "", "projects", "create", "demo", "--repository-url", "git@github.com:example/demo.git", "--workflow", "default", "-o", "json")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	var p gen.Project
	if err := json.Unmarshal([]byte(res.out), &p); err != nil || p.Id != newProjects || p.Name != "demo" || p.WorkflowId != workflowID {
		t.Errorf("project %+v, %v", p, err)
	}
}

func TestProjectsCreateNeedsRepositoryAndWorkflow(t *testing.T) {
	t.Parallel()
	_, env := newProjectsFake(t)
	for name, args := range map[string][]string{
		"no repository": {"projects", "create", "demo", "--workflow", "default"},
		"no workflow":   {"projects", "create", "demo", "--repository-url", "git@github.com:example/demo.git"},
	} {
		if res := run(t, env, "", args...); res.code != exitUsage {
			t.Errorf("%s: code %d: %s", name, res.code, res.errOut)
		}
	}
	if res := run(t, env, "", "projects", "create"); res.code == 0 {
		t.Error("a project needs a name")
	}
	res := run(t, env, "", "projects", "create", "demo", "--repository-url", "x", "--workflow", "nope")
	if res.code != exitFailed || !strings.Contains(res.errOut, `no workflow with the name "nope"`) {
		t.Errorf("code %d: %s", res.code, res.errOut)
	}
}

func TestProjectsShowFindsAnArchivedProjectByName(t *testing.T) {
	t.Parallel()
	_, env := newProjectsFake(t)
	res := run(t, env, "", "projects", "show", "old-shop")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	for _, want := range []string{"old-shop", oldID.String(), "every runner", "main", "archived"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	res = run(t, env, "", "projects", "show", shopID.String(), "-o", "json")
	var p gen.Project
	if err := json.Unmarshal([]byte(res.out), &p); err != nil || p.Id != shopID || !p.Private || p.WorkflowId != workflowID {
		t.Errorf("json %s, %v", res.out, err)
	}
}

func TestProjectsShowPrintsThePushRule(t *testing.T) {
	t.Parallel()
	_, env := newProjectsFake(t)
	tests := []struct {
		project string
		want    []string
	}{
		{"shop-api", []string{"require sign-off false", "require signature true", "blocked paths secrets/"}},
		{"old-shop", []string{"require sign-off false", "require signature false", "blocked paths none"}},
	}
	for _, tc := range tests {
		t.Run(tc.project, func(t *testing.T) {
			t.Parallel()
			res := run(t, env, "", "projects", "show", tc.project)
			if res.code != 0 {
				t.Fatalf("code %d: %s", res.code, res.errOut)
			}
			var rows []string
			for line := range strings.Lines(res.out) {
				rows = append(rows, strings.Join(strings.Fields(line), " "))
			}
			for _, want := range tc.want {
				if !slices.Contains(rows, want) {
					t.Errorf("output lacks the row %q:\n%s", want, res.out)
				}
			}
		})
	}
	t.Run("help", func(t *testing.T) {
		t.Parallel()
		res := run(t, env, "", "projects", "show", "--help")
		if res.code != 0 || !strings.Contains(res.out, "push rule") {
			t.Errorf("code %d, the help does not name the push rule: %s%s", res.code, res.out, res.errOut)
		}
	})
}

func TestProjectsShowKeepsAHostileNameOnOneLine(t *testing.T) {
	t.Parallel()
	f, env := newProjectsFake(t)
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v1/projects/"+shopID.String() {
			return false
		}
		p := project(shopID, "evil\x1b[31m\nname")
		_ = json.NewEncoder(w).Encode(p)
		return true
	}
	res := run(t, env, "", "projects", "show", shopID.String())
	if res.code != 0 || strings.Contains(res.out, "\x1b") || strings.Contains(res.out, "evil\n") {
		t.Errorf("code %d: %q", res.code, res.out)
	}
}

func TestProjectsListStillWorks(t *testing.T) {
	t.Parallel()
	_, env := newProjectsFake(t)
	res := run(t, env, "", "projects", "list")
	if res.code != 0 || !strings.Contains(res.out, "shop-api") || !strings.Contains(res.out, "Blog") {
		t.Errorf("code %d: %q %s", res.code, res.out, res.errOut)
	}
}

func TestProjectsShowAndLiftAMergeHold(t *testing.T) {
	t.Parallel()
	f, env := newProjectsFake(t)
	since := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	number := int64(7)
	held := project(shopID, "shop-api")
	held.DefaultBranchChecks = &gen.DefaultBranchChecks{
		State: "red", CheckedAt: since, HeadSha: "aaaaaaa",
		RedChecks: []gen.RedCheck{{Name: "test\x1b[2J", Url: "https://github.com/o/r/runs/1"}},
		MergeHold: &gen.MergeHold{Since: since, RepairTaskNumber: &number},
	}
	lifted := 0
	next := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.URL.Path == "/v1/projects/"+shopID.String()+"/lift-merge-hold" && r.Method == http.MethodPost:
			lifted++
		case r.URL.Path == "/v1/projects" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(gen.ProjectList{Items: []gen.Project{held}})
			return true
		case r.URL.Path != "/v1/projects/"+shopID.String():
			return next(w, r)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(held)
		return true
	}
	r := run(t, env, "", "projects", "show", "shop-api")
	for _, want := range []string{"held since 2026-01-02T03:04:05Z", "repair task", "https://github.com/o/r/runs/1", "red"} {
		if r.code != 0 || !strings.Contains(r.out, want) {
			t.Errorf("show: %d, no %q in %s", r.code, want, r.out)
		}
	}
	if strings.Contains(r.out, "\x1b") {
		t.Error("the name of a check kept a control character")
	}
	r = run(t, env, "", "projects", "lift-merge-hold", "shop-api")
	if r.code != 0 || lifted != 1 || !strings.Contains(r.out, "Lifted the merge hold of project shop-api") {
		t.Errorf("lift: %d, %d, %s%s", r.code, lifted, r.out, r.errOut)
	}
}

func TestProjectsCreateSendsThePushRule(t *testing.T) {
	t.Parallel()
	f, env := newProjectsFake(t)
	res := run(t, env, "", "projects", "create", "new", "--repository-url", "https://github.com/example/new.git", "--workflow", "default",
		"--require-signoff", "--blocked-path", "secrets/")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	got, _ := bodyKeys(t, f)
	want := map[string]any{"require_signoff": true, "blocked_paths": []any{"secrets/"}}
	if a := mustJSON(t, got["push_rule"]); a != mustJSON(t, want) {
		t.Errorf("push_rule = %s", a)
	}
}

func TestProjectsUpdateRefusesBothWaysToSetBlockedPaths(t *testing.T) {
	t.Parallel()
	_, env := newProjectsFake(t)
	res := run(t, env, "", "projects", "update", "shop-api", "--blocked-path", "a", "--no-blocked-paths")
	if res.code != exitUsage {
		t.Errorf("code %d: %s", res.code, res.errOut)
	}
}
