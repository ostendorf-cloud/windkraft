// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/decisions"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// recordFile is a file of a record as a runner reports it.
func recordFile(number int, status, title, body string) wire.IndexFile {
	return wire.IndexFile{
		Path: fmt.Sprintf("decisions/%04d-x.md", number),
		Content: fmt.Sprintf("---\nstatus: %s\ndate: 2026-03-02\n---\n\n# %s\n\n## Context\n\n%s\n",
			status, title, body),
	}
}

// index reports the index of a repository for a run, as the hub does.
func (e *env) index(run uuid.UUID, repository string, files ...wire.IndexFile) {
	e.t.Helper()
	if _, err := decisions.Apply(e.t.Context(), e.pool, &wire.RepositoryIndex{
		Type: wire.TypeRepositoryIndex, RunID: run, RepositoryURL: "https://github.com/example/" + repository,
		Commit: strings.Repeat("a", 40), Files: files, Skipped: []wire.SkippedFile{},
	}); err != nil {
		e.t.Fatalf("Apply: %v", err)
	}
}

// startOne starts a task of a project and returns the run the hub was asked for.
func (e *schedEnv) startOne(project uuid.UUID, title string) engine.RunStart {
	e.t.Helper()
	task := e.taskOfPriority(project, title, "normal")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	n := len(e.hub.starts)
	e.tick()
	if len(e.hub.starts) != n+1 {
		e.t.Fatalf("starts = %d, want %d", len(e.hub.starts), n+1)
	}
	return e.hub.starts[n]
}

func decisionTitles(t *testing.T, e *env, query string) []string {
	t.Helper()
	list := decode[gen.DecisionList](t, e.do(http.MethodGet, "/decisions"+query, nil), http.StatusOK)
	out := []string{}
	for _, d := range list.Items {
		out = append(out, d.Title)
	}
	return out
}

func TestDecisionsFromARunToTheAPIAndTheNextBrief(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	marked := agentStep("build")
	marked["agent"].(map[string]any)["read_other_repositories"] = true
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{
		"name": "flow", "steps": []map[string]any{marked},
	}), http.StatusCreated)
	plain := e.workflow("plain", "build")
	shop := e.project("shop", w.Id)
	platform := e.project("platform", w.Id)
	web := e.project("web", plain.Id)
	e.runnerOf("r1", "personal", 10, true)

	settings := settingsBody(nil, nil, nil)
	settings["decisions_project"] = platform.Id
	set := decode[gen.Settings](t, e.do(http.MethodPut, "/settings", settings), http.StatusOK)
	if string(set.DecisionsProject) != `"`+platform.Id.String()+`"` {
		t.Fatalf("decisions project = %s", set.DecisionsProject)
	}

	first := e.startOne(shop.Id, "one")
	var indexed []string
	for _, r := range first.IndexRepositories {
		indexed = append(indexed, r.URL)
	}
	wantIndexed := []string{"https://github.com/example/shop", "https://github.com/example/platform"}
	if !slices.Equal(indexed, wantIndexed) {
		t.Errorf("index = %v, want %v", indexed, wantIndexed)
	}
	if strings.Contains(first.Brief, "# Concept and decision records") {
		t.Errorf("a brief without an index has the section:\n%s", first.Brief)
	}
	// A step that reads no other repository does not index the global one.
	other := e.startOne(web.Id, "other")
	if len(other.IndexRepositories) != 1 || other.IndexRepositories[0].URL != "https://github.com/example/web" {
		t.Errorf("index of a plain step = %+v", other.IndexRepositories)
	}

	e.index(first.RunID, "shop",
		wire.IndexFile{Path: wire.ConceptFile, Content: "# Shop\n\nA shop.\n"},
		recordFile(1, "accepted", "Use one database", "Orders live in PostgreSQL."),
		recordFile(2, "proposed", "Add a cache", "Reads are slow."),
		wire.IndexFile{Path: "decisions/0003-x.md", Content: "no front matter"})
	e.index(first.RunID, "platform", recordFile(1, "accepted", "Sign every commit", "History is evidence."))
	e.index(other.RunID, "web", recordFile(4, "accepted", "Render on the server", "Phones are slow."))

	all := decisionTitles(t, e.env, "")
	want := []string{"Sign every commit", "Use one database", "Add a cache", "Render on the server"}
	if !slices.Equal(all, want) {
		t.Errorf("list = %q, want %q", all, want)
	}
	for query, want := range map[string][]string{
		"?project_id=" + shop.Id.String():                      {"Sign every commit", "Use one database", "Add a cache"},
		"?project_id=" + shop.Id.String() + "&status=proposed": {"Add a cache"},
		"?status=proposed,accepted&scope=project":              {"Use one database", "Add a cache", "Render on the server"},
		"?scope=global":           {"Sign every commit"},
		"?q=postgresql":           {"Use one database"},
		"?q=slow&status=accepted": {"Render on the server"},
		"?q=nothing-like-this":    {},
		"?project_id=" + web.Id.String() + "&q=evidence+-history": {},
	} {
		if got := decisionTitles(t, e.env, query); !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", query, got, want)
		}
	}
	n, paged := pages(t, e.env, "/decisions", func(rec *httptest.ResponseRecorder) ([]string, *string) {
		list := decode[gen.DecisionList](t, rec, http.StatusOK)
		var out []string
		for _, d := range list.Items {
			out = append(out, d.Title)
		}
		return out, list.NextCursor
	})
	if n != 2 || !slices.Equal(paged, all) {
		t.Errorf("%d pages: %q", n, paged)
	}
	expectField(t, expectProblem(t, e.do(http.MethodGet, "/decisions?project_id="+uuid.NewString(), nil), http.StatusBadRequest, gen.ValidationFailed),
		"project_id", gen.UnknownProject)

	list := decode[gen.DecisionList](t, e.do(http.MethodGet, "/decisions?q=postgresql", nil), http.StatusOK)
	got := decode[gen.DecisionDetail](t, e.do(http.MethodGet, "/decisions/"+list.Items[0].Id.String(), nil), http.StatusOK)
	wantURL := "https://github.com/example/shop/blob/" + strings.Repeat("a", 40) + "/decisions/0001-x.md"
	if got.Url != wantURL || !strings.Contains(got.Body, "Orders live in PostgreSQL.") || got.Scope != "project" || got.Summary != "Orders live in PostgreSQL." {
		t.Errorf("decision = %+v", got)
	}
	expectProblem(t, e.do(http.MethodGet, "/decisions/"+uuid.NewString(), nil), http.StatusNotFound, gen.NotFound)

	concept := decode[gen.ProjectConcept](t, e.do(http.MethodGet, "/projects/"+shop.Id.String()+"/concept", nil), http.StatusOK)
	if concept.Concept == nil || !strings.Contains(*concept.Concept, "A shop.") || concept.Skipped == nil || len(*concept.Skipped) != 1 {
		t.Errorf("concept = %+v", concept)
	}
	empty := decode[gen.ProjectConcept](t, e.do(http.MethodGet, "/projects/"+platform.Id.String()+"/concept", nil), http.StatusOK)
	if empty.Concept != nil || empty.Commit == nil {
		t.Errorf("a repository without a concept = %+v", empty)
	}

	// The next brief names the concept and the accepted records, and the runner
	// gets the commits the server has.
	second := e.startOne(shop.Id, "two")
	for _, want := range []string{"# Concept and decision records", "`CONCEPT.md` in the root", "0001 Use one database", "0001 Sign every commit (global)", "project_id=" + shop.Id.String()} {
		if !strings.Contains(second.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, second.Brief)
		}
	}
	for _, not := range []string{"Add a cache", "Render on the server"} {
		if strings.Contains(second.Brief, not) {
			t.Errorf("the brief names %q", not)
		}
	}
	if second.IndexRepositories[0].Commit != strings.Repeat("a", 40) {
		t.Errorf("index = %+v", second.IndexRepositories)
	}

	// A task of the global project has the global records in its own worktree.
	own := e.startOne(platform.Id, "three").Brief
	for _, want := range []string{"0001 Sign every commit (global)", "those marked global are in `decisions/` too"} {
		if !strings.Contains(own, want) {
			t.Errorf("the brief of the global project lacks %q:\n%s", want, own)
		}
	}
	if strings.Contains(own, "no copy of its repository") {
		t.Errorf("the brief of the global project denies its own records:\n%s", own)
	}

	// Without the field the setting stays, and null clears it.
	kept := decode[gen.Settings](t, e.do(http.MethodPut, "/settings", settingsBody(nil, nil, nil)), http.StatusOK)
	if string(kept.DecisionsProject) == "null" {
		t.Error("a body without the field cleared the decisions project")
	}
	expectProblem(t, e.do(http.MethodPatch, "/projects/"+platform.Id.String(), map[string]any{"archived": true}), http.StatusConflict, gen.InvalidState)
	settings["decisions_project"] = nil
	cleared := decode[gen.Settings](t, e.do(http.MethodPut, "/settings", settings), http.StatusOK)
	if string(cleared.DecisionsProject) != "null" {
		t.Errorf("cleared = %s", cleared.DecisionsProject)
	}
	settings["decisions_project"] = uuid.New()
	expectField(t, expectProblem(t, e.do(http.MethodPut, "/settings", settings), http.StatusBadRequest, gen.ValidationFailed), "decisions_project", gen.UnknownProject)

	// The records of an archived project are left out, and it cannot be the
	// project of the global records.
	e.exec("UPDATE projects SET archived = true WHERE id = $1", web.Id)
	settings["decisions_project"] = web.Id
	expectField(t, expectProblem(t, e.do(http.MethodPut, "/settings", settings), http.StatusBadRequest, gen.ValidationFailed), "decisions_project", gen.ArchivedProject)
	if got := decisionTitles(t, e.env, "?q=server"); len(got) != 0 {
		t.Errorf("an archived project: %q", got)
	}
}

// A turn of the orchestrator names the global records and those of the projects
// its events are about.
func TestATurnNamesTheDecisionRecords(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	other := e.env.project("billing", e.project.WorkflowId)
	var run uuid.UUID
	// A run of a project is what a report belongs to.
	if err := e.pool.QueryRow(t.Context(), `WITH t AS (
			INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'x', 'new', 'agent') RETURNING id),
		s AS (INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
			SELECT id, 'build', 'Build', $2, 'a', 'claude', 'm' FROM t RETURNING id)
		INSERT INTO runs (session_id, attempt, state, ended_at) SELECT id, 1, 'succeeded', now() FROM s RETURNING id`,
		other.Id, e.runner).Scan(&run); err != nil {
		t.Fatal(err)
	}
	e.index(run, "billing", recordFile(1, "accepted", "Bill monthly", "Fees."))

	_, turn := e.decide("What did we decide about billing?")
	if strings.Contains(turn.Brief, "Bill monthly") {
		t.Errorf("a turn about no project names its records:\n%s", turn.Brief)
	}
	settings := settingsBody(nil, nil, nil)
	settings["decisions_project"] = other.Id
	decode[gen.Settings](t, e.do(http.MethodPut, "/settings", settings), http.StatusOK)
	e.finish(turn, done(nil))
	_, turn = e.decide("And now?")
	if !strings.Contains(turn.Brief, "Bill monthly") || !strings.Contains(turn.Brief, "0001") {
		t.Errorf("a turn does not name the global record:\n%s", turn.Brief)
	}
}

// An event of a task brings the records of its project into the turn.
func TestATurnNamesTheRecordsOfTheProjectOfAnEvent(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	billing := e.env.project("billing", e.project.WorkflowId)
	task := e.taskOfPriority(billing.Id, "One", "normal")
	var run uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `WITH s AS (
			INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
			VALUES ($1, 'build', 'Build', $2, 'a', 'claude', 'm') RETURNING id)
		INSERT INTO runs (session_id, attempt, state, ended_at) SELECT id, 1, 'succeeded', now() FROM s RETURNING id`,
		task.Id, e.runner).Scan(&run); err != nil {
		t.Fatal(err)
	}
	e.index(run, "billing", recordFile(1, "accepted", "Bill monthly", "Fees."))

	e.cancel(task.Id)
	e.clock.Advance(61 * time.Second)
	e.finish2(e.turn(), `{"outcome":"decide","comment":"Needs a look."}`)
	all := e.starts()
	if brief := all[len(all)-1].Brief; !strings.Contains(brief, "Bill monthly") || !strings.Contains(brief, "billing") {
		t.Errorf("the turn does not name the record of the project of its event:\n%s", brief)
	}
}
