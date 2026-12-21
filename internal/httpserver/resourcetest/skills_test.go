// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func TestStartNamesTheSkillsRepositoryTheRefAndTheSkills(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	_, start := e.running(project.Id)

	want := engine.SkillsSource{RepositoryURL: skillsRepository, Ref: skillsRef}
	if start.Skills.RepositoryURL != want.RepositoryURL || start.Skills.Ref != want.Ref || len(start.Skills.Names) != 1 || start.Skills.Names[0] != "windkraft-plan" {
		t.Errorf("skills = %+v", start.Skills)
	}
	// The brief points to the rules and holds no text of the step.
	if !strings.Contains(start.Brief, "The rules of this step are the core rules at the start of this file") || strings.Contains(start.Brief, "# Instruction") {
		t.Errorf("brief = %q", start.Brief)
	}
	var url *string
	var commit *string
	if err := e.pool.QueryRow(t.Context(), "SELECT skills_repository_url, skills_commit FROM runs WHERE id = $1", start.RunID).Scan(&url, &commit); err != nil {
		t.Fatal(err)
	}
	if url == nil || *url != skillsRepository || commit != nil {
		t.Errorf("run = %v %v: the repository is stored at the start, the commit when the runner reports it", url, commit)
	}
}

func TestTaskPinOverridesThePinOfTheInstallation(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task := e.started(project.Id)
	e.exec("UPDATE tasks SET skills_ref = $2 WHERE id = $1", task.Id, strings.Repeat("c", 40))
	e.tick()
	start := e.hub.lastStart(t)
	if start.TaskID != task.Id || start.Skills.Ref != strings.Repeat("c", 40) || start.Skills.RepositoryURL != skillsRepository {
		t.Errorf("start = %+v", start.Skills)
	}
}

func TestStepInstructionReachesTheBrief(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	e.exec(`UPDATE workflows SET document = jsonb_set(document, '{steps,0,agent,instruction}', '"Do it the old way."')`)
	_, start := e.running(project.Id)
	if !strings.Contains(start.Brief, "# Instruction\nDo it the old way.") {
		t.Errorf("brief = %q", start.Brief)
	}
}

func TestWithoutASkillsRepositoryNoRunStartsAndTheTaskShowsWhy(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	e.exec("UPDATE settings SET skills_repository_url = '', skills_ref = ''")
	task := e.started(project.Id)
	e.tick()
	if len(e.hub.starts) != 0 {
		t.Fatalf("a run started without rules: %+v", e.hub.starts)
	}
	got := e.getTask(task.Id)
	if got.State != gen.TaskState("needs_attention") || got.AttentionDetail == nil || *got.AttentionDetail != "No skills repository is set. An administrator sets it in Settings." {
		t.Errorf("task = %+v", got)
	}
	var runs int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM runs").Scan(&runs); err != nil || runs != 0 {
		t.Errorf("%d runs were created, %v", runs, err)
	}
}

func TestStartedFrameStoresTheCommitAndTheRunShowsIt(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	commit := strings.Repeat("a", 40)
	// The tick sent a started frame without a commit, like an old runner. Take it back.
	e.exec("UPDATE runs SET state = 'starting', started_at = NULL WHERE id = $1", start.RunID)
	if err := e.svc.Reports().RunStarted(t.Context(), start.RunID, commit); err != nil {
		t.Fatal(err)
	}
	// A repeated frame does not change it.
	if err := e.svc.Reports().RunStarted(t.Context(), start.RunID, strings.Repeat("b", 40)); err != nil {
		t.Fatal(err)
	}
	list := decode[gen.SessionList](t, e.do(http.MethodGet, "/sessions?task_id="+task.Id.String(), nil), http.StatusOK)
	if len(list.Items) != 1 || len(list.Items[0].Runs) != 1 {
		t.Fatalf("sessions = %+v", list)
	}
	run := list.Items[0].Runs[0]
	if run.SkillsCommit == nil || *run.SkillsCommit != commit || run.SkillsRepositoryUrl == nil || *run.SkillsRepositoryUrl != skillsRepository {
		t.Errorf("run = %+v", run)
	}
}

func TestSettingsSkills(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	put := func(url, ref string) *httptest.ResponseRecorder {
		return e.do(http.MethodPut, "/settings", map[string]any{
			"independent_family":  false,
			"suggestion_projects": map[string]any{"tool": nil, "prompt": nil, "skill": nil},
			"skills":              map[string]any{"repository_url": url, "ref": ref},
		})
	}
	ok := decode[gen.Settings](t, put("git@git.example.com:team/skills.git", "v1.2.3"), http.StatusOK)
	if ok.Skills.RepositoryUrl != "git@git.example.com:team/skills.git" || ok.Skills.Ref != "v1.2.3" {
		t.Errorf("skills = %+v", ok.Skills)
	}
	for _, c := range []struct{ url, ref string }{
		{"https://example.com/team/skills", strings.Repeat("a", 40)},
		{"ssh://git@example.com/team/skills.git", "release/2026"},
		{"", ""},
	} {
		decode[gen.Settings](t, put(c.url, c.ref), http.StatusOK)
	}
	got := decode[gen.Settings](t, e.do(http.MethodGet, "/settings", nil), http.StatusOK)
	if got.Skills.RepositoryUrl != "" || got.Skills.Ref != "" {
		t.Errorf("skills = %+v", got.Skills)
	}

	for _, c := range []struct {
		name, url, ref, field string
		code                  gen.FieldErrorCode
	}{
		{"file address", "file:///etc", "v1", "skills.repository_url", gen.InvalidRepositoryUrl},
		{"http address", "http://example.com/a", "v1", "skills.repository_url", gen.InvalidRepositoryUrl},
		{"address with a space", "https://example.com/a b", "v1", "skills.repository_url", gen.InvalidRepositoryUrl},
		{"address like an option", "--upload-pack=x", "v1", "skills.repository_url", gen.InvalidRepositoryUrl},
		{"ref like an option", "https://example.com/a", "--all", "skills.ref", gen.InvalidRef},
		{"ref with dots", "https://example.com/a", "a..b", "skills.ref", gen.InvalidRef},
		{"ref with a space", "https://example.com/a", "a b", "skills.ref", gen.InvalidRef},
		{"ref of upper case hex", "https://example.com/a", "ABCDEF0123456789ABCDEF0123456789ABCDEF01", "skills.ref", gen.InvalidRef},
		{"address without a ref", "https://example.com/a", "", "skills.ref", gen.SkillsIncomplete},
		{"ref without an address", "", "v1", "skills.repository_url", gen.SkillsIncomplete},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := expectProblem(t, put(c.url, c.ref), http.StatusBadRequest, gen.ValidationFailed)
			expectField(t, p, c.field, c.code)
		})
	}
}
