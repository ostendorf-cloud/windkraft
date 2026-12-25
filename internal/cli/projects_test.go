// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func projectNamed(n int, name string, archived bool) gen.Project {
	return gen.Project{Id: id(n), Name: name, Archived: archived}
}

// projectsServer serves the active and the archived projects, and one project by ID.
func projectsServer(t *testing.T, active, archived []gen.Project) (*Client, func() []string) {
	t.Helper()
	return newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/projects" {
			items := active
			if r.URL.Query().Get("archived") == "true" {
				// The API adds the archived projects to the active ones.
				items = append(append([]gen.Project{}, active...), archived...)
			}
			_ = json.NewEncoder(w).Encode(gen.ProjectList{Items: items})
			return
		}
		for _, p := range append(append([]gen.Project{}, active...), archived...) {
			if r.URL.Path == "/v1/projects/"+p.Id.String() {
				_ = json.NewEncoder(w).Encode(p)
				return
			}
		}
		writeProblem(w, http.StatusNotFound, gen.NotFound)
	})
}

func writeProblem(w http.ResponseWriter, status int, code gen.ErrorCode) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(gen.Problem{Type: "about:blank", Title: "problem", Status: status, Code: code})
}

func TestFindAnyProject(t *testing.T) {
	active := []gen.Project{projectNamed(1, "shop", false), projectNamed(2, "Blog", false), projectNamed(3, "twin", false)}
	archived := []gen.Project{projectNamed(4, "old", true), projectNamed(5, "twin", true), projectNamed(6, "blog", true)}
	c, seen := projectsServer(t, active, archived)
	ctx := t.Context()

	// An ID is one call to the project and no list.
	got, err := c.FindAnyProject(ctx, id(4).String())
	if err != nil || got.Id != id(4) || !got.Archived {
		t.Fatalf("by ID = %+v, %v", got, err)
	}
	if len(seen()) != 1 || !strings.HasPrefix(seen()[0], "/v1/projects/"+id(4).String()) {
		t.Errorf("calls = %v", seen())
	}
	if got, err := c.FindAnyProject(ctx, " shop "); err != nil || got.Id != id(1) {
		t.Errorf("name = %+v, %v", got, err)
	}
	if got, err := c.FindAnyProject(ctx, "old"); err != nil || got.Id != id(4) || !got.Archived {
		t.Errorf("archived name = %+v, %v", got, err)
	}
	// "Blog" fits exactly one project, "blog" only with the case ignored fits two.
	if got, err := c.FindAnyProject(ctx, "Blog"); err != nil || got.Id != id(2) {
		t.Errorf("exact name = %+v, %v", got, err)
	}
	if _, err := c.FindAnyProject(ctx, "BLOG"); err == nil || !strings.Contains(err.Error(), "use the ID") {
		t.Errorf("ambiguous without case = %v", err)
	}
	if _, err := c.FindAnyProject(ctx, "twin"); err == nil || !strings.Contains(err.Error(), "2 projects are named") {
		t.Errorf("ambiguous = %v", err)
	}
	if _, err := c.FindAnyProject(ctx, "missing"); err == nil || !strings.Contains(err.Error(), "no project named") {
		t.Errorf("missing = %v", err)
	}
	if _, err := c.FindAnyProject(ctx, " "); err == nil {
		t.Error("an empty reference is an error")
	}
	if _, err := c.FindAnyProject(ctx, id(9).String()); err == nil {
		t.Error("an unknown ID is an error")
	}
}

func TestFindProjectSkipsArchivedProjects(t *testing.T) {
	c, _ := projectsServer(t, []gen.Project{projectNamed(1, "shop", false)}, []gen.Project{projectNamed(4, "old", true)})
	if _, err := c.FindProject(t.Context(), "old"); err == nil {
		t.Error("FindProject found an archived project")
	}
}

func TestUpdateProjectSendsOnlyTheFieldsSet(t *testing.T) {
	var body string
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw := make([]byte, 512)
		n, _ := r.Body.Read(raw)
		body = string(raw[:n])
		if r.Method != http.MethodPatch || r.URL.Path != "/v1/projects/"+id(1).String() {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(projectNamed(1, "shop", false))
	})
	level := gen.OwnerDecisions
	if _, err := c.UpdateProject(t.Context(), id(1), gen.ProjectUpdate{DefaultAskLevel: &level}); err != nil {
		t.Fatal(err)
	}
	if body != `{"default_ask_level":"owner_decisions"}` {
		t.Errorf("body = %s", body)
	}
	none := []uuid.UUID{}
	if _, err := c.UpdateProject(t.Context(), id(1), gen.ProjectUpdate{RunnerIds: &none}); err != nil {
		t.Fatal(err)
	}
	if body != `{"runner_ids":[]}` {
		t.Errorf("body = %s", body)
	}
}

func TestWorkflowID(t *testing.T) {
	c, seen := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(gen.WorkflowList{Items: []gen.Workflow{{Id: id(1), Name: "default"}, {Id: id(2), Name: "twin"}, {Id: id(3), Name: "twin"}}})
	})
	ctx := t.Context()
	if got, err := c.WorkflowID(ctx, id(7).String()); err != nil || got != id(7) || len(seen()) != 0 {
		t.Errorf("by ID = %v, %v, calls %v", got, err, seen())
	}
	if got, err := c.WorkflowID(ctx, "default"); err != nil || got != id(1) {
		t.Errorf("by name = %v, %v", got, err)
	}
	if _, err := c.WorkflowID(ctx, "twin"); err == nil || !strings.Contains(err.Error(), "use the ID") {
		t.Errorf("ambiguous = %v", err)
	}
	if got, err := c.WorkflowID(ctx, "DEFAULT"); err != nil || got != id(1) {
		t.Errorf("DEFAULT = %v, %v", got, err)
	}
}
