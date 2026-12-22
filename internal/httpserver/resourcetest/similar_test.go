// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// titled inserts a task with a title in a state.
func (e *env) titled(project uuid.UUID, title, state string) {
	e.t.Helper()
	id := e.task(project, state, map[bool]string{true: "only"}[state == "active" || state == "needs_attention"])
	e.exec("UPDATE tasks SET title = $2 WHERE id = $1", id, title)
}

func (e *env) similarTitles(title string, project *uuid.UUID) []string {
	e.t.Helper()
	query := url.Values{"title": {title}}
	if project != nil {
		query.Set("project_id", project.String())
	}
	list := decode[gen.SimilarTaskList](e.t, e.do(http.MethodGet, "/tasks/similar?"+query.Encode(), nil), http.StatusOK)
	titles := []string{}
	for _, t := range list.Items {
		titles = append(titles, t.Title)
	}
	return titles
}

func TestListSimilarTasks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wf := e.workflow("plain", "only")
	shop, other, archived := e.project("shop", wf.Id), e.project("other", wf.Id), e.project("old", wf.Id)
	e.titled(shop.Id, "Add cursor pagination", "backlog")
	e.titled(shop.Id, "Add cursor pagination to the list", "active")
	e.titled(shop.Id, "Add cursor pagination to the order list", "needs_attention")
	e.titled(shop.Id, "Add cursor pagination again", "new")
	e.titled(shop.Id, "Add cursor pagination done", "done")
	e.titled(shop.Id, "Add cursor pagination canceled", "canceled")
	e.titled(shop.Id, "Fix the runner restart", "backlog")
	e.titled(other.Id, "Add cursor pagination elsewhere", "backlog")
	e.titled(archived.Id, "Add cursor pagination archived", "backlog")
	e.exec("UPDATE projects SET archived = true WHERE id = $1", archived.Id)

	want := []string{
		"Add cursor pagination", "Add cursor pagination again", "Add cursor pagination to the list",
		"Add cursor pagination to the order list",
	}
	if got := e.similarTitles("Add cursor pagination", &shop.Id); !slices.Equal(got, want) {
		t.Errorf("similar in the project = %q, want %q", got, want)
	}
	// Without a project every project counts, and at most 5 are listed.
	all := e.similarTitles("Add cursor pagination", nil)
	if len(all) != 5 || !slices.Contains(all, "Add cursor pagination elsewhere") || all[0] != "Add cursor pagination" {
		t.Errorf("similar in all projects = %q", all)
	}
	if got := e.similarTitles("Something else entirely", &shop.Id); len(got) != 0 {
		t.Errorf("similar to an unrelated title = %q", got)
	}

	unknown := e.do(http.MethodGet, "/tasks/similar?title=x&project_id="+uuid.NewString(), nil)
	expectField(t, expectProblem(t, unknown, http.StatusBadRequest, gen.ErrorCode("validation_failed")), "project_id", gen.UnknownProject)
	for _, query := range []string{"", "?title=", "?title=" + strings.Repeat("a", 201)} {
		if rec := e.do(http.MethodGet, "/tasks/similar"+query, nil); rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("GET /tasks/similar%.20s = %d, want a client error", query, rec.Code)
		}
	}
}

func TestCreateTaskNamesALikelyDuplicate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wf := e.workflow("plain", "only")
	shop, other := e.project("shop", wf.Id), e.project("other", wf.Id)
	e.titled(shop.Id, "Put the task's web address into the brief", "backlog")
	create := func(project uuid.UUID, title string) gen.Task {
		t.Helper()
		return decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project, "title": title, "state": "backlog"}), http.StatusCreated)
	}

	got := create(shop.Id, "Give a run the web address of its task")
	if got.LikelyDuplicate == nil || got.LikelyDuplicate.Title != "Put the task's web address into the brief" {
		t.Errorf("likely duplicate = %+v", got.LikelyDuplicate)
	}
	if again := e.do(http.MethodGet, "/tasks/"+got.Id.String(), nil); strings.Contains(again.Body.String(), "likely_duplicate") {
		t.Errorf("GET has the field: %s", again.Body)
	}
	// Another project does not count, and a task is no duplicate of itself.
	if got := create(other.Id, "Give a run the web address of its task"); got.LikelyDuplicate != nil {
		t.Errorf("a duplicate across projects: %+v", got.LikelyDuplicate)
	}
}

func TestResultMarksLikelyDuplicates(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	tools := e.project("tool-project", e.workflow("tools", "only").Id)
	decode[gen.Settings](t, e.do(http.MethodPut, "/settings", settingsBody(tools.Id, tools.Id, nil)), http.StatusOK)
	e.titled(project.Id, "Put the task's web address into the brief", "backlog")
	e.titled(tools.Id, "Retry a failed download of the plugin", "backlog")

	_, start := e.running(project.Id)
	e.finishRun(start.RunID, `{"outcome":"no_questions","comment":"Found some.",
		"new_tasks":[
			{"title":"Give a run the web address of its task"},
			{"title":"Split the importer, part one"},
			{"title":"Split the importer, part two"}],
		"suggestions":[{"target":"tool","title":"Retry the failed download of a plugin","description":"Seen in the log."}]}`)

	list := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks", nil), http.StatusOK)
	noted := map[string]string{}
	for _, it := range list.Items {
		comments := decode[gen.CommentList](t, e.do(http.MethodGet, "/tasks/"+it.Id.String()+"/comments", nil), http.StatusOK)
		for _, c := range comments.Items {
			if c.Code != nil && *c.Code == engine.CodeLikelyDuplicate {
				noted[it.Title] = c.Body
			}
		}
	}
	if len(noted) != 2 ||
		!strings.HasSuffix(noted["Give a run the web address of its task"], ": Put the task's web address into the brief") ||
		!strings.HasSuffix(noted["Retry the failed download of a plugin"], ": Retry a failed download of the plugin") {
		t.Errorf("likely duplicates = %q", noted)
	}
}
