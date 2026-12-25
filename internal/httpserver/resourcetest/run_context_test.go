// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// startedWith is what an ended run started with and used. A nil value is unknown.
type startedWith struct {
	step    string
	brief   *int64
	plugins *string // the JSON array of the column
	skills  []string
	tokens  int
}

// endedRunWith inserts an ended run of a task.
func (e *schedEnv) endedRunWith(runner, task uuid.UUID, at time.Time, w startedWith) {
	e.t.Helper()
	e.exec(`WITH s AS (
			INSERT INTO sessions (task_id, step_key, step_name, runner_id, agent_type, model, ended)
			VALUES ($1, $2, $2, $3, 'claude', 'sonnet', true) RETURNING id)
		INSERT INTO runs (session_id, attempt, state, started_at, ended_at, brief_bytes, plugins, skills,
			usage_requests, usage_costed_requests, usage_input_tokens, usage_output_tokens, usage_cache_read_tokens, usage_cache_creation_tokens, usage_cost_micros)
		SELECT id, 1, 'succeeded', $4, $4, $5, $6::jsonb, $7::text[], 1, 0, $8, 0, 0, 0, 0 FROM s`,
		task, w.step, runner, at, w.brief, w.plugins, w.skills, w.tokens)
}

func size(n int64) *int64   { return &n }
func text(s string) *string { return &s }

func TestTaskUsageNamesTheBriefsPluginsAndSkills(t *testing.T) {
	t.Parallel()
	e := newOpinionEnv(t, 4)
	at := e.clock.Now().Add(-time.Hour)
	path := "/tasks/" + e.task.Id.String() + "/usage"

	e.endedRunWith(e.runner, e.task.Id, at, startedWith{step: "build"})
	unknown := decode[gen.TaskUsage](t, e.do(http.MethodGet, path, nil), http.StatusOK)
	if unknown.Plugins != nil || unknown.Skills != nil || unknown.Steps[0].Brief != nil {
		t.Fatalf("a task without a known value = %+v", unknown)
	}

	e.endedRunWith(e.runner, e.task.Id, at, startedWith{step: "build", brief: size(1000), plugins: text(`[{"id":"b@m","version":"1"}]`), skills: []string{"z"}})
	e.endedRunWith(e.runner, e.task.Id, at, startedWith{step: "build", brief: size(3000), plugins: text(`[{"id":"b@m","version":"2"}]`), skills: []string{}})
	e.endedRunWith(e.runner, e.task.Id, at, startedWith{step: "review", plugins: text(`[{"id":"a@m","version":""}]`), skills: []string{"c", "z"}})
	// A run of an opinion round counts too.
	e.opinions()
	e.exec(`UPDATE runs SET skills = '{opinion}' WHERE session_id IN (SELECT id FROM sessions WHERE opinion_job_id IS NOT NULL)`)

	got := decode[gen.TaskUsage](t, e.do(http.MethodGet, path, nil), http.StatusOK)
	if diff := cmp.Diff(&gen.TaskRunNames{Runs: 3, Names: []string{"a@m", "b@m"}}, got.Plugins); diff != "" {
		t.Errorf("plugins (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(&gen.TaskRunNames{Runs: 5, Names: []string{"c", "opinion", "z"}}, got.Skills); diff != "" {
		t.Errorf("skills (-want +got):\n%s", diff)
	}
	for _, st := range got.Steps {
		if st.StepKey == "build" {
			if diff := cmp.Diff(&gen.StepBrief{Runs: 2, AverageBytes: 2000, LargestBytes: 3000}, st.Brief); diff != "" {
				t.Errorf("brief (-want +got):\n%s", diff)
			}
		}
	}
}

// A row of the input by plugin set or skill, without the fields that are not set.
type runRow struct {
	ID      string
	Plugins []string
	Runs    int64
	Tokens  int64
	PerRun  int64
}

func runRows(rows []gen.UsageReviewRow) []runRow {
	out := []runRow{}
	for _, r := range rows {
		row := runRow{ID: r.Id, Runs: *r.Runs, Tokens: *r.TotalTokens, PerRun: *r.TokensPerRun}
		if r.Plugins != nil {
			row.Plugins = *r.Plugins
		}
		out = append(out, row)
	}
	return out
}

func TestUsageReviewSumsPluginSetsAndSkills(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	task := e.doneTask(e.project.Id)
	at := e.clock.Now().Add(-time.Hour)
	for _, w := range []startedWith{
		{step: "build", brief: size(1000), plugins: text(`[{"id":"a@m","version":"1"},{"id":"b@m","version":"1"}]`), skills: []string{"x", "y"}, tokens: 100},
		// Other versions and another order are the same set.
		{step: "build", brief: size(3000), plugins: text(`[{"id":"b@m","version":"2"},{"id":"a@m","version":"2"}]`), skills: []string{"x"}, tokens: 200},
		{step: "build", plugins: text(`[{"id":"c@m","version":""}]`), skills: []string{}, tokens: 50},
		{step: "build", plugins: text(`[]`), tokens: 10},
		{step: "build", tokens: 5},
	} {
		e.endedRunWith(e.runner, task, at, w)
	}
	asked := e.request()
	start := e.next()
	n := e.review(asked.Id).Numbers
	if diff := cmp.Diff([]runRow{
		{ID: "plugins:1", Plugins: []string{"a@m", "b@m"}, Runs: 2, Tokens: 300, PerRun: 150},
		{ID: "plugins:2", Plugins: []string{"c@m"}, Runs: 1, Tokens: 50, PerRun: 50},
		{ID: "plugins:none", Runs: 1, Tokens: 10, PerRun: 10},
		{ID: "plugins:unknown", Runs: 1, Tokens: 5, PerRun: 5},
	}, runRows(*n.Plugins)); diff != "" {
		t.Errorf("plugin sets (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]runRow{
		{ID: "skill:x", Runs: 2, Tokens: 300, PerRun: 150},
		{ID: "skill:y", Runs: 1, Tokens: 100, PerRun: 100},
		{ID: "skills:none", Runs: 1, Tokens: 50, PerRun: 50},
		{ID: "skills:unknown", Runs: 2, Tokens: 15, PerRun: 7},
	}, runRows(*n.Skills)); diff != "" {
		t.Errorf("skills (-want +got):\n%s", diff)
	}
	if s := n.Steps[0]; s.BriefRuns == nil || *s.BriefRuns != 2 || *s.AverageBriefBytes != 2000 || *s.LargestBriefBytes != 3000 {
		t.Errorf("step = %+v", s)
	}
	// A finding may name the new rows.
	e.finishRun(start.RunID, report([]string{"skill:x", "plugins:1"}))
	got := e.review(asked.Id)
	if got.Findings == nil || len(got.Findings) != 1 || len(got.Findings[0].Refs) != 2 {
		t.Errorf("review = %+v", got)
	}
}
