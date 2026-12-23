// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// base creates a profile, a workflow and returns the workflow.
func (e *env) base() gen.Workflow {
	e.t.Helper()
	return e.workflow("flow", "plan", "build")
}

func (e *env) runner(name string) uuid.UUID {
	e.t.Helper()
	return decode[gen.RunnerWithToken](e.t, e.do(http.MethodPost, "/runners", runnerBody(name)), http.StatusCreated).Runner.Id
}

func TestProjectLifecycle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()
	r1, r2 := e.runner("r1"), e.runner("r2")

	created := decode[gen.Project](t, e.do(http.MethodPost, "/projects", map[string]any{
		"name": "shop", "repository_url": "git@github.com:example/shop.git", "workflow_id": w.Id, "runner_ids": []uuid.UUID{r1},
	}), http.StatusCreated)
	if created.DefaultBranch != "main" || created.Archived || len(created.RunnerIds) != 1 || created.RunnerIds[0] != r1 {
		t.Fatalf("created = %+v", created)
	}

	// No runner list means every runner, and the field is an empty list.
	open := e.project("open", w.Id)
	if open.RunnerIds == nil || len(open.RunnerIds) != 0 {
		t.Errorf("runner_ids = %#v", open.RunnerIds)
	}

	got := decode[gen.Project](t, e.do(http.MethodGet, "/projects/"+created.Id.String(), nil), http.StatusOK)
	if got.Name != "shop" || len(got.RunnerIds) != 1 {
		t.Errorf("get = %+v", got)
	}

	updated := decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+created.Id.String(), map[string]any{
		"name": "shop-api", "default_branch": "trunk", "runner_ids": []uuid.UUID{r2, r1},
	}), http.StatusOK)
	if updated.Name != "shop-api" || updated.DefaultBranch != "trunk" || len(updated.RunnerIds) != 2 || updated.RepositoryUrl != created.RepositoryUrl {
		t.Errorf("updated = %+v", updated)
	}

	cleared := decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+created.Id.String(), map[string]any{"runner_ids": []uuid.UUID{}}), http.StatusOK)
	if len(cleared.RunnerIds) != 0 || cleared.Name != "shop-api" {
		t.Errorf("cleared = %+v", cleared)
	}
}

func TestProjectCreateErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()
	r := e.runner("r")
	body := func(mutate func(map[string]any)) map[string]any {
		b := map[string]any{"name": "p", "repository_url": "https://github.com/example/p", "workflow_id": w.Id}
		mutate(b)
		return b
	}

	t.Run("unknown workflow", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, "/projects", body(func(b map[string]any) { b["workflow_id"] = uuid.New() })), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "workflow_id", gen.UnknownWorkflow)
	})
	t.Run("unknown runner", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, "/projects", body(func(b map[string]any) { b["runner_ids"] = []uuid.UUID{r, uuid.New()} })), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "runner_ids[1]", gen.UnknownRunner)
	})
	t.Run("repeated runner", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, "/projects", body(func(b map[string]any) { b["runner_ids"] = []uuid.UUID{r, r} })), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "runner_ids[1]", gen.NotUnique)
	})
	t.Run("bad repository", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, "/projects", body(func(b map[string]any) { b["repository_url"] = "https://example.com/x/y" })), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "repository_url", gen.InvalidFormat)
	})
	t.Run("missing name", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, "/projects", body(func(b map[string]any) { delete(b, "name") })), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "name", gen.Required)
	})
	t.Run("nothing was created", func(t *testing.T) {
		list := decode[gen.ProjectList](t, e.do(http.MethodGet, "/projects", nil), http.StatusOK)
		if len(list.Items) != 0 {
			t.Errorf("projects = %+v", list.Items)
		}
	})
}

func TestProjectUpdateRules(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()
	p := e.project("shop", w.Id)
	path := "/projects/" + p.Id.String()

	t.Run("not found", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodGet, "/projects/"+uuid.NewString(), nil), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodPatch, "/projects/"+uuid.NewString(), map[string]any{"name": "x"}), http.StatusNotFound, gen.NotFound)
	})
	t.Run("unknown workflow", func(t *testing.T) {
		pr := expectProblem(t, e.do(http.MethodPatch, path, map[string]any{"workflow_id": uuid.New()}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, pr, "workflow_id", gen.UnknownWorkflow)
	})

	task := e.task(p.Id, "active", "build")
	t.Run("open task blocks archive and repository change", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPatch, path, map[string]any{"archived": true}), http.StatusConflict, gen.InvalidState)
		expectProblem(t, e.do(http.MethodPatch, path, map[string]any{"repository_url": "https://github.com/example/other"}), http.StatusConflict, gen.InvalidState)
		// The same repository is not a change.
		decode[gen.Project](t, e.do(http.MethodPatch, path, map[string]any{"repository_url": p.RepositoryUrl, "name": "renamed"}), http.StatusOK)
	})
	t.Run("a new workflow applies", func(t *testing.T) {
		other := e.workflow("other", "plan")
		changed := decode[gen.Project](t, e.do(http.MethodPatch, path, map[string]any{"workflow_id": other.Id}), http.StatusOK)
		if changed.WorkflowId != other.Id {
			t.Errorf("workflow = %s", changed.WorkflowId)
		}
	})
	t.Run("closed tasks do not block", func(t *testing.T) {
		e.exec("UPDATE tasks SET state = 'done', step_status = NULL WHERE id = $1", task)
		got := decode[gen.Project](t, e.do(http.MethodPatch, path, map[string]any{"archived": true}), http.StatusOK)
		if !got.Archived {
			t.Errorf("project = %+v", got)
		}
	})
	t.Run("a project of the settings cannot be archived", func(t *testing.T) {
		named := e.project("named", w.Id)
		decode[gen.Settings](t, e.do(http.MethodPut, "/settings", settingsBody(named.Id, nil, nil)), http.StatusOK)
		expectProblem(t, e.do(http.MethodPatch, "/projects/"+named.Id.String(), map[string]any{"archived": true}), http.StatusConflict, gen.InvalidState)
	})
}

func TestProjectListArchivedAndPagination(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()
	for _, n := range []string{"e", "b", "d", "a", "c"} {
		e.project(n, w.Id)
	}
	archived := e.project("z", w.Id)
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+archived.Id.String(), map[string]any{"archived": true}), http.StatusOK)

	names := func(rec *httptest.ResponseRecorder) ([]string, *string) {
		list := decode[gen.ProjectList](t, rec, http.StatusOK)
		out := make([]string, 0, len(list.Items))
		for _, p := range list.Items {
			out = append(out, p.Name)
		}
		return out, list.NextCursor
	}
	count, got := pages(t, e, "/projects", names)
	if count != 3 || !slices.Equal(got, []string{"a", "b", "c", "d", "e"}) {
		t.Errorf("pages = %d, names = %v", count, got)
	}
	all, _ := names(e.do(http.MethodGet, "/projects?archived=true&limit=50", nil))
	if !slices.Equal(all, []string{"a", "b", "c", "d", "e", "z"}) {
		t.Errorf("with archived = %v", all)
	}
}

func TestPaginationAfterANameWithTheReplacementCharacter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()
	// Three equal names, so the first page ends with one in every collation.
	// The name stays out of the repository URL.
	const name = "a\uFFFDb"
	for _, repo := range []string{"one", "two", "three"} {
		decode[gen.Project](t, e.do(http.MethodPost, "/projects", map[string]any{
			"name": name, "repository_url": "https://github.com/example/" + repo, "workflow_id": w.Id,
		}), http.StatusCreated)
	}

	count, got := pages(t, e, "/projects", func(rec *httptest.ResponseRecorder) ([]string, *string) {
		list := decode[gen.ProjectList](t, rec, http.StatusOK)
		out := make([]string, 0, len(list.Items))
		for _, p := range list.Items {
			out = append(out, p.Name)
		}
		return out, list.NextCursor
	})
	if count != 2 || !slices.Equal(got, []string{name, name, name}) {
		t.Errorf("pages = %d, names = %q", count, got)
	}
}

// The cursor holds the name of the last item of a page, and JSON writes "&" as
// six bytes: the server must accept the longest cursor it hands out.
func TestPaginationAfterALongestName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		list       string
		nameLength int
		body       func(e *env, name string) map[string]any
	}{
		{"projects", 100, func(e *env, name string) map[string]any {
			return map[string]any{
				"name": name, "repository_url": "https://github.com/example/longest-name",
				"workflow_id": e.base().Id, "private": true,
			}
		}},
		{"runners", 60, func(_ *env, name string) map[string]any { return runnerBody(name) }},
	} {
		t.Run(tc.list, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			// Equal names: page 1 ends with a longest one in every collation.
			name := strings.Repeat("&", tc.nameLength)
			body := tc.body(e, name)
			for range 3 {
				if rec := e.do(http.MethodPost, "/"+tc.list, body); rec.Code != http.StatusCreated {
					t.Fatalf("create: status = %d: %s", rec.Code, rec.Body.String())
				}
			}
			count, got := pages(t, e, "/"+tc.list, func(rec *httptest.ResponseRecorder) ([]string, *string) {
				list := decode[struct {
					Items []struct {
						Name string `json:"name"`
					} `json:"items"`
					NextCursor *string `json:"next_cursor"`
				}](t, rec, http.StatusOK)
				out := make([]string, 0, len(list.Items))
				for _, item := range list.Items {
					out = append(out, item.Name)
				}
				return out, list.NextCursor
			})
			if count != 2 || !slices.Equal(got, []string{name, name, name}) {
				t.Errorf("pages = %d, names = %v", count, got)
			}
		})
	}
}

func TestPaginationWithEqualNamesAndAnInsertBetweenPages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()
	// Five projects, three of them with the same name.
	for _, n := range []string{"b", "b", "a", "b", "c"} {
		e.project(n, w.Id)
	}

	first := decode[gen.ProjectList](t, e.do(http.MethodGet, "/projects?limit=2", nil), http.StatusOK)
	if len(first.Items) != 2 || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	// A project that sorts before the cursor appears between the pages: it
	// must not shift or repeat anything on the next pages.
	e.project("0-early", w.Id)
	// And one that sorts after: it shows up.
	e.project("d", w.Id)

	var rest []gen.Project
	cursor := first.NextCursor
	for range 10 {
		page := decode[gen.ProjectList](t, e.do(http.MethodGet, "/projects?limit=2&cursor="+*cursor, nil), http.StatusOK)
		rest = append(rest, page.Items...)
		if page.NextCursor == nil {
			break
		}
		cursor = page.NextCursor
	}
	seen := map[uuid.UUID]bool{}
	var names []string
	for _, p := range append(first.Items, rest...) {
		if seen[p.Id] {
			t.Errorf("project %s appears twice", p.Id)
		}
		seen[p.Id] = true
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{"a", "b", "b", "b", "c", "d"}) {
		t.Errorf("names across the pages = %v", names)
	}
}

func TestProjectDefaultAskLevel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()

	plain := e.project("plain", w.Id)
	if plain.DefaultAskLevel != gen.Everything {
		t.Errorf("default_ask_level without a value = %q", plain.DefaultAskLevel)
	}
	owner := decode[gen.Project](t, e.do(http.MethodPost, "/projects", map[string]any{
		"name": "owner", "repository_url": "git@github.com:example/owner.git", "workflow_id": w.Id, "default_ask_level": "owner_decisions",
	}), http.StatusCreated)
	if owner.DefaultAskLevel != gen.OwnerDecisions {
		t.Errorf("created = %+v", owner)
	}
	expectProblem(t, e.do(http.MethodPost, "/projects", map[string]any{
		"name": "bad", "repository_url": "git@github.com:example/bad.git", "workflow_id": w.Id, "default_ask_level": "sometimes",
	}), http.StatusBadRequest, gen.ValidationFailed)

	updated := decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+plain.Id.String(), map[string]any{"default_ask_level": "owner_decisions"}), http.StatusOK)
	if updated.DefaultAskLevel != gen.OwnerDecisions {
		t.Errorf("updated = %+v", updated)
	}
	kept := decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+plain.Id.String(), map[string]any{"name": "renamed"}), http.StatusOK)
	if kept.DefaultAskLevel != gen.OwnerDecisions {
		t.Errorf("a patch without the level changed it: %+v", kept)
	}
	got := decode[gen.Project](t, e.do(http.MethodGet, "/projects/"+plain.Id.String(), nil), http.StatusOK)
	if got.DefaultAskLevel != gen.OwnerDecisions {
		t.Errorf("get = %+v", got)
	}
}

func TestProjectPushRule(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()

	plain := e.project("plain", w.Id)
	if plain.PushRule.RequireSignoff || plain.PushRule.RequireSignature || plain.PushRule.BlockedPaths == nil || len(plain.PushRule.BlockedPaths) != 0 {
		t.Errorf("the default rule = %+v", plain.PushRule)
	}
	strict := decode[gen.Project](t, e.do(http.MethodPost, "/projects", map[string]any{
		"name": "strict", "repository_url": "git@github.com:example/strict.git", "workflow_id": w.Id,
		"push_rule": map[string]any{"require_signoff": true, "blocked_paths": []string{"secrets/", "*.pem"}},
	}), http.StatusCreated)
	if !strict.PushRule.RequireSignoff || strict.PushRule.RequireSignature || !slices.Equal(strict.PushRule.BlockedPaths, []string{"secrets/", "*.pem"}) {
		t.Errorf("created = %+v", strict.PushRule)
	}

	// A patch without the rule keeps it. A patch with a rule replaces all of it.
	kept := decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+strict.Id.String(), map[string]any{"name": "renamed"}), http.StatusOK)
	if !kept.PushRule.RequireSignoff || len(kept.PushRule.BlockedPaths) != 2 {
		t.Errorf("a patch without the rule changed it: %+v", kept.PushRule)
	}
	replaced := decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+strict.Id.String(), map[string]any{
		"push_rule": map[string]any{"require_signature": true},
	}), http.StatusOK)
	if replaced.PushRule.RequireSignoff || !replaced.PushRule.RequireSignature || len(replaced.PushRule.BlockedPaths) != 0 {
		t.Errorf("replaced = %+v", replaced.PushRule)
	}
	got := decode[gen.Project](t, e.do(http.MethodGet, "/projects/"+strict.Id.String(), nil), http.StatusOK)
	if !got.PushRule.RequireSignature {
		t.Errorf("get = %+v", got.PushRule)
	}

	tests := []struct {
		name     string
		patterns []string
		code     gen.FieldErrorCode
		field    string
	}{
		{"an empty pattern", []string{" "}, gen.TooShort, "push_rule.blocked_paths"},
		{"a pattern with a line break", []string{"a\nb"}, gen.InvalidFormat, "push_rule.blocked_paths"},
		{"a pattern git cannot read", []string{"[a.key"}, gen.InvalidFormat, "push_rule.blocked_paths"},
		{"a long pattern", []string{strings.Repeat("x", 201)}, gen.TooLong, "push_rule.blocked_paths[0]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := expectProblem(t, e.do(http.MethodPatch, "/projects/"+plain.Id.String(), map[string]any{
				"push_rule": map[string]any{"blocked_paths": tt.patterns},
			}), http.StatusBadRequest, gen.ValidationFailed)
			expectField(t, p, tt.field, tt.code)
		})
	}
	t.Run("too many patterns", func(t *testing.T) {
		many := make([]string, 101)
		for i := range many {
			many[i] = "p"
		}
		p := expectProblem(t, e.do(http.MethodPost, "/projects", map[string]any{
			"name": "many", "repository_url": "git@github.com:example/many.git", "workflow_id": w.Id,
			"push_rule": map[string]any{"blocked_paths": many},
		}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "push_rule.blocked_paths", gen.TooLong)
	})
}
