// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func settingsBody(tool, prompt, skill any) map[string]any {
	return settingsWith(map[string]any{"tool": tool, "prompt": prompt, "skill": skill})
}

// settingsWith is a body of the settings.
func settingsWith(projects map[string]any) map[string]any {
	return map[string]any{
		"independent_family":  false,
		"suggestion_projects": projects,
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
	t.Run("a target of the suggestions is missing", func(t *testing.T) {
		all := map[string]any{"tool": nil, "prompt": nil, "skill": nil}
		for target := range all {
			projects := maps.Clone(all)
			delete(projects, target)
			expectProblem(t, e.do(http.MethodPut, "/settings", map[string]any{"suggestion_projects": projects}), http.StatusBadRequest, gen.ValidationFailed)
		}
	})
	t.Run("no suggestion projects", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPut, "/settings", map[string]any{"suggestion_projects": nil}), http.StatusBadRequest, gen.ValidationFailed)
	})
	t.Run("nothing changed after the errors", func(t *testing.T) {
		got := decode[gen.Settings](t, e.do(http.MethodGet, "/settings", nil), http.StatusOK)
		if got.SuggestionProjects.Prompt != nil || got.SuggestionProjects.Skill != nil {
			t.Errorf("settings = %+v", got)
		}
	})
}

func TestSettingsKeepMissingFields(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.base()
	p := e.project("one", w.Id)

	// Every field has a value that is not the default.
	all := map[string]any{
		"independent_family":  true,
		"suggestion_projects": map[string]any{"tool": p.Id, "prompt": p.Id, "skill": p.Id},
		"task_limits":         map[string]any{"cost_usd": 5, "runs": 12, "run_seconds": 60},
		"default_run":         map[string]any{"provider": "claude"},
		"opinion_runs":        []any{map[string]any{"provider": "claude"}, map[string]any{"provider": "codex"}},
	}
	// Another value for each field, sent alone.
	other := map[string]any{
		"independent_family":  false,
		"suggestion_projects": map[string]any{"tool": nil, "prompt": nil, "skill": nil},
		"task_limits":         map[string]any{"cost_usd": 7, "runs": 3, "run_seconds": 30},
		"default_run":         map[string]any{"provider": "codex"},
		"opinion_runs":        []any{},
	}
	read := func(res *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		return decode[map[string]any](t, res, http.StatusOK)
	}
	asJSON := func(v any) string {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var out any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		raw, err = json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for field, value := range other {
		before := read(e.do(http.MethodPut, "/settings", all))
		after := read(e.do(http.MethodPut, "/settings", map[string]any{field: value}))
		want := maps.Clone(before)
		want[field] = value
		if asJSON(after) != asJSON(want) {
			t.Errorf("only %s: %s, want %s", field, asJSON(after), asJSON(want))
		}
	}

	before := read(e.do(http.MethodPut, "/settings", all))
	after := read(e.do(http.MethodPut, "/settings", map[string]any{}))
	if asJSON(after) != asJSON(before) {
		t.Errorf("empty body: %s, want %s", asJSON(after), asJSON(before))
	}
}
