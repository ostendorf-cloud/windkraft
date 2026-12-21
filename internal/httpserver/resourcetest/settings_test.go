// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

func settingsBody(tool, prompt, skill any) map[string]any {
	return settingsWith(map[string]any{"tool": tool, "prompt": prompt, "skill": skill})
}

// settingsWith is a body of the settings with the skills repository every test environment has.
func settingsWith(projects map[string]any) map[string]any {
	return map[string]any{
		"independent_family":  false,
		"suggestion_projects": projects,
		"skills":              map[string]any{"repository_url": skillsRepository, "ref": skillsRef},
	}
}

func TestSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()
	p1, p2 := e.project("one", w.Id), e.project("two", w.Id)

	initial := decode[gen.Settings](t, e.do(http.MethodGet, "/settings", nil), http.StatusOK)
	if initial.SuggestionProjects.Tool != nil || initial.SuggestionProjects.Prompt != nil || initial.SuggestionProjects.Skill != nil {
		t.Errorf("initial = %+v", initial)
	}

	set := decode[gen.Settings](t, e.do(http.MethodPut, "/settings", settingsBody(p1.Id, p2.Id, nil)), http.StatusOK)
	if *set.SuggestionProjects.Tool != p1.Id || *set.SuggestionProjects.Prompt != p2.Id || set.SuggestionProjects.Skill != nil {
		t.Errorf("set = %+v", set)
	}
	got := decode[gen.Settings](t, e.do(http.MethodGet, "/settings", nil), http.StatusOK)
	if *got.SuggestionProjects.Tool != p1.Id {
		t.Errorf("get = %+v", got)
	}

	reset := decode[gen.Settings](t, e.do(http.MethodPut, "/settings", settingsBody(nil, nil, nil)), http.StatusOK)
	if reset.SuggestionProjects.Tool != nil {
		t.Errorf("reset = %+v", reset)
	}
}

func TestSettingsErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()
	live := e.project("live", w.Id)
	gone := e.project("gone", w.Id)
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+gone.Id.String(), map[string]any{"archived": true}), http.StatusOK)

	t.Run("unknown project", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPut, "/settings", settingsBody(live.Id, uuid.New(), nil)), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "suggestion_projects.prompt", gen.UnknownProject)
	})
	t.Run("archived project", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPut, "/settings", settingsBody(nil, nil, gone.Id)), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "suggestion_projects.skill", gen.ArchivedProject)
	})
	t.Run("missing field", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPut, "/settings", map[string]any{}), http.StatusBadRequest, gen.ValidationFailed)
	})
	t.Run("nothing changed after the errors", func(t *testing.T) {
		got := decode[gen.Settings](t, e.do(http.MethodGet, "/settings", nil), http.StatusOK)
		if got.SuggestionProjects.Prompt != nil || got.SuggestionProjects.Skill != nil {
			t.Errorf("settings = %+v", got)
		}
	})
}

func TestDefaultsAreCreatedOnceAndPass(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	logger := nopLogger()

	for range 2 {
		if err := workflow.EnsureDefaults(t.Context(), e.pool, logger); err != nil {
			t.Fatalf("EnsureDefaults: %v", err)
		}
	}
	list := decode[gen.WorkflowList](t, e.do(http.MethodGet, "/workflows", nil), http.StatusOK)
	if len(list.Items) != 2 ||
		list.Items[0].Name != workflow.DefaultWorkflowName || len(list.Items[0].Steps) != 13 ||
		list.Items[1].Name != workflow.WaitForMergeWorkflowName || len(list.Items[1].Steps) != 13 {
		t.Fatalf("workflows = %+v", list.Items)
	}
	profiles := decode[gen.AgentProfileList](t, e.do(http.MethodGet, "/agent-profiles", nil), http.StatusOK)
	if len(profiles.Items) != 2 || profiles.Items[0].Name != "claude-opus" || profiles.Items[1].Name != "claude-sonnet" {
		t.Errorf("profiles = %+v", profiles.Items)
	}

	// A person can change the default: it stays changed at the next start.
	w := list.Items[0]
	steps := w.Steps[:2]
	decode[gen.Workflow](t, e.do(http.MethodPut, "/workflows/"+w.Id.String(), map[string]any{"name": "mine", "version": w.Version, "steps": steps}), http.StatusOK)
	if err := workflow.EnsureDefaults(t.Context(), e.pool, logger); err != nil {
		t.Fatalf("EnsureDefaults: %v", err)
	}
	list = decode[gen.WorkflowList](t, e.do(http.MethodGet, "/workflows", nil), http.StatusOK)
	// The order of the names depends on the collation of the database.
	var names []string
	for _, item := range list.Items {
		names = append(names, item.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"Wait for merge", "mine"}) {
		t.Errorf("the defaults came back: %+v", list.Items)
	}
}
