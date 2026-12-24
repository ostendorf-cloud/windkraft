// SPDX-License-Identifier: Elastic-2.0

package activity_test

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/activity"
	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Run(m)) }

// workflowDocument is a custom workflow whose review sends back with an outcome
// of its own name.
const workflowDocument = `{"shape":2,"steps":[
 {"key":"build","name":"Build","type":"agent","agent":{"instruction":"Do it.","timeout_seconds":600},"outcomes":[{"key":"built","to":"next"}]},
 {"key":"look","name":"Look","type":"agent","agent":{"instruction":"Do it.","timeout_seconds":600},"outcomes":[{"key":"fine","to":"done"},{"key":"redo","to":"build"},{"key":"again","to":"look"},{"key":"jump","to":"ship"}]},
 {"key":"ship","name":"Ship","type":"agent","agent":{"instruction":"Do it.","timeout_seconds":600},"outcomes":[{"key":"shipped","to":"next"}]}]}`

var t0 = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

// at is a time of the first day of the test, given in minutes.
func at(minutes int) time.Time { return t0.Add(time.Duration(minutes) * time.Minute) }

type world struct {
	t       *testing.T
	pool    *pgxpool.Pool
	project uuid.UUID
	task    uuid.UUID
	user    uuid.UUID
	runners map[string]uuid.UUID
}

func (w *world) insert(sql string, args ...any) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.pool.QueryRow(w.t.Context(), sql, args...).Scan(&id); err != nil {
		w.t.Fatalf("seed %q: %v", sql, err)
	}
	return id
}

func newWorld(t *testing.T) *world {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	w := &world{t: t, pool: pool, runners: map[string]uuid.UUID{}}
	workflow := w.insert(`INSERT INTO workflows (name) VALUES ('w') RETURNING id`)
	revision := w.insert(`INSERT INTO workflow_revisions (workflow_id, number, document) VALUES ($1, 1, $2) RETURNING id`, workflow, workflowDocument)
	if _, err := pool.Exec(t.Context(), `UPDATE workflows SET revision_id = $1 WHERE id = $2`, revision, workflow); err != nil {
		t.Fatalf("set the revision: %v", err)
	}
	w.project = w.insert(`INSERT INTO projects (name, repository_url, workflow_id) VALUES ('p', 'https://github.com/o/p', $1) RETURNING id`, workflow)
	w.task = w.insert(`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'Fix it', 'new', 'agent') RETURNING id`, w.project)
	w.user = w.insert(`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'someone', '', now(), now()) RETURNING id`)
	return w
}

type run struct {
	runner, account string
	// step is a key of the workflow, or "chat" or "sort" for a run without a task.
	step                    string
	state, outcome, failure string
	from                    time.Time
	// to is zero for a live run.
	to time.Time
}

func (w *world) run(r run) uuid.UUID {
	w.t.Helper()
	if r.runner == "" {
		r.runner = "alpha"
	}
	if r.step == "" {
		r.step = "build"
	}
	if r.state == "" {
		r.state = "succeeded"
		if r.to.IsZero() {
			r.state = "running"
		}
	}
	if _, ok := w.runners[r.runner]; !ok {
		w.runners[r.runner] = w.insert(`INSERT INTO runners (name, enabled, token_hash) VALUES ($1::text, true, sha256(convert_to($1::text, 'UTF8'))) RETURNING id`, r.runner)
	}
	runner := w.runners[r.runner]
	var task, initiative, message *uuid.UUID
	key, name := r.step, "Step "+r.step
	switch r.step {
	case "chat":
		// A turn of a chat from before the upgrade keeps its place in the history.
		if _, err := w.pool.Exec(w.t.Context(), `ALTER TABLE initiatives DISABLE TRIGGER USER`); err != nil {
			w.t.Fatalf("seed: %v", err)
		}
		id := w.insert(`INSERT INTO initiatives (title, idea, state, created_by_user_id) VALUES ('Talk', 'Talk', 'asking', $1) RETURNING id`, w.user)
		initiative, key, name = &id, "converse", "Conversation"
	case "sort":
		id := w.insert(`INSERT INTO messages (body, created_by_user_id) VALUES ('hello', $1) RETURNING id`, w.user)
		message, name = &id, "Sorting"
	default:
		// A session of its own for every run keeps the alive index free.
		id := w.insert(`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'Fix it', 'new', 'agent') RETURNING id`, w.project)
		task = &id
	}
	session := w.insert(`INSERT INTO sessions (task_id, initiative_id, message_id, step_key, step_name, runner_id, account, agent_type, model, ended)
		VALUES ($1, $2, $3, $4, $5, $6, 'a', 'claude', '', true) RETURNING id`, task, initiative, message, key, name, runner)
	var ended *time.Time
	if !r.to.IsZero() {
		ended = &r.to
	}
	return w.insert(`INSERT INTO runs (session_id, attempt, state, account, outcome, failure, created_at, ended_at)
		VALUES ($1, 1, $2, nullif($3, ''), nullif($4, ''), nullif($5, ''), $6, $7) RETURNING id`,
		session, r.state, r.account, r.outcome, r.failure, r.from, ended)
}

func (w *world) handlers(now time.Time) *activity.Handlers {
	return activity.NewHandlers(activity.New(w.pool, 0), func() time.Time { return now })
}

func (w *world) activity(now time.Time, p gen.GetRunActivityParams) gen.RunActivity {
	w.t.Helper()
	res, err := w.handlers(now).GetRunActivity(w.t.Context(), gen.GetRunActivityRequestObject{Params: p})
	if err != nil {
		w.t.Fatalf("activity: %v", err)
	}
	return gen.RunActivity(res.(gen.GetRunActivity200JSONResponse))
}

func (w *world) endings(p gen.GetRunEndingsParams) gen.RunEndings {
	w.t.Helper()
	res, err := w.handlers(at(10_000)).GetRunEndings(w.t.Context(), gen.GetRunEndingsRequestObject{Params: p})
	if err != nil {
		w.t.Fatalf("endings: %v", err)
	}
	return gen.RunEndings(res.(gen.GetRunEndings200JSONResponse))
}

// loads writes each bucket as "minute average peak".
func loads(buckets []gen.RunLoad) []string {
	out := []string{}
	for _, b := range buckets {
		out = append(out, fmt.Sprintf("%d %.3g %d", int(b.Start.Sub(t0).Minutes()), b.Average, b.Peak))
	}
	return out
}

// points writes each point as "minute label average peak".
func points(points []gen.RunActivityPoint) []string {
	out := []string{}
	for _, p := range points {
		out = append(out, fmt.Sprintf("%d %s %.3g %d", int(p.Start.Sub(t0).Minutes()), p.Label, p.Average, p.Peak))
	}
	return out
}

func span(from int) gen.GetRunActivityParams {
	bucket := gen.GetRunActivityParamsBucket("1h")
	return gen.GetRunActivityParams{From: at(from), To: at(300), Bucket: &bucket}
}

func TestActivity(t *testing.T) {
	w := newWorld(t)
	// Over three buckets, and one that began before the range.
	w.run(run{account: "a", from: at(30), to: at(150)})
	w.run(run{runner: "beta", from: at(-60), to: at(15)})
	// Two at once for ten minutes, the second ends as a third starts.
	w.run(run{account: "a", step: "look", from: at(60), to: at(70)})
	w.run(run{account: "b", step: "look", from: at(70), to: at(80)})
	// Live until now, in a bucket that is not over.
	w.run(run{runner: "beta", account: "b", step: "chat", from: at(180)})
	w.run(run{runner: "beta", account: "b", step: "sort", from: at(195), to: at(210)})
	// Outside the range.
	w.run(run{from: at(-120), to: at(0)})
	w.run(run{from: at(300), to: at(310)})

	got := w.activity(at(210), span(0))
	want := []string{
		"0 0.75 1",  // 30 minutes of one run and 15 of another, never at once.
		"60 1.33 2", // The long run, and ten minutes each of two others.
		"120 0.5 1", // Half of the long run.
		"180 1.5 2", // Divided by the 30 minutes that have passed.
	}
	if diff := cmp.Diff(want, loads(got.Buckets)); diff != "" {
		t.Errorf("buckets (-want +got):\n%s", diff)
	}
	wantPoints := []string{
		"0 alpha 0.5 1", "0 beta 0.25 1", "60 alpha 1.33 2", "120 alpha 0.5 1", "180 beta 1.5 2",
	}
	if diff := cmp.Diff(wantPoints, points(got.Points)); diff != "" {
		t.Errorf("by runner (-want +got):\n%s", diff)
	}

	params := span(0)
	group := gen.RunGroupByAccount
	params.GroupBy = &group
	byAccount := w.activity(at(210), params)
	wantPoints = []string{"0  0.25 1", "0 a 0.5 1", "60 a 1.17 2", "60 b 0.167 1", "120 a 0.5 1", "180 b 1.5 2"}
	if diff := cmp.Diff(wantPoints, points(byAccount.Points)); diff != "" {
		t.Errorf("by account (-want +got):\n%s", diff)
	}

	group = gen.RunGroupByStep
	byStep := w.activity(at(210), params)
	var keys []string
	for _, p := range byStep.Points {
		if p.Start.Equal(at(180)) {
			keys = append(keys, p.Key)
		}
	}
	if diff := cmp.Diff([]string{"@chat", "@sort"}, keys); diff != "" {
		t.Errorf("kinds of work without a task (-want +got):\n%s", diff)
	}

	// A project filter leaves out the runs without a task.
	params = span(180)
	params.Project = &w.project
	if got := w.activity(at(210), params); len(got.Buckets) != 0 {
		t.Errorf("a chat and a sorting count for a project: %v", loads(got.Buckets))
	}
	params = span(0)
	runner := w.runners["beta"]
	params.Runner = &runner
	if diff := cmp.Diff([]string{"0 0.25 1", "180 1.5 2"}, loads(w.activity(at(210), params).Buckets)); diff != "" {
		t.Errorf("one runner (-want +got):\n%s", diff)
	}
	params = span(0)
	account := "b"
	params.Account = &account
	if diff := cmp.Diff([]string{"60 0.167 1", "180 1.5 2"}, loads(w.activity(at(210), params).Buckets)); diff != "" {
		t.Errorf("one account (-want +got):\n%s", diff)
	}
}

func TestRangeErrors(t *testing.T) {
	w := newWorld(t)
	bucket := func(s string) *gen.GetRunActivityParamsBucket { b := gen.GetRunActivityParamsBucket(s); return &b }
	for name, p := range map[string]gen.GetRunActivityParams{
		"from is not before to": {From: at(10), To: at(10)},
		"longer than a year":    {From: t0, To: t0.AddDate(0, 0, 367), Bucket: bucket("1d")},
		"too many buckets":      {From: t0, To: t0.AddDate(0, 0, 4), Bucket: bucket("5m")},
		"unknown bucket":        {From: t0, To: at(10), Bucket: bucket("2h")},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := w.handlers(at(0)).GetRunActivity(t.Context(), gen.GetRunActivityRequestObject{Params: p})
			var pe *problem.Error
			if !errors.As(err, &pe) || len(pe.Fields) != 1 || pe.Fields[0].Field != "from" || pe.Fields[0].Code != gen.OutOfRange {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestEndings(t *testing.T) {
	w := newWorld(t)
	ended := func(r run, minute int) uuid.UUID {
		r.from, r.to = at(minute), at(minute+5)
		return w.run(r)
	}
	ended(run{outcome: "built"}, 0)                                           // done
	ended(run{step: "look", outcome: "redo"}, 1)                              // sent back, by its own name
	ended(run{step: "look", outcome: "again"}, 2)                             // done: the same step is not earlier
	ended(run{step: "look", outcome: "jump"}, 3)                              // done: a later step
	ended(run{step: "gone", outcome: "redo"}, 4)                              // done: the step is no longer there
	ended(run{step: "chat"}, 5)                                               // done: no task
	ended(run{state: "failed", failure: "exit_code"}, 6)                      // failed
	ended(run{state: "lost"}, 7)                                              // failed
	ended(run{state: "stopped"}, 8)                                           // other
	ended(run{state: "failed", failure: "usage_limit"}, 9)                    // other
	ended(run{outcome: "blocked"}, 10)                                        // other
	slow := ended(run{step: "look", state: "failed", failure: "timeout"}, 61) // timeout
	w.run(run{from: at(20)})                                                  // live: not counted

	bucket := gen.GetRunEndingsParamsBucket("1h")
	got := w.endings(gen.GetRunEndingsParams{From: at(0), To: at(120), Bucket: &bucket})
	want := gen.RunEndingCounts{Done: 5, SentBack: 1, Failed: 2, Timeout: 1, Other: 3}
	if diff := cmp.Diff(want, got.Totals); diff != "" {
		t.Errorf("totals (-want +got):\n%s", diff)
	}
	wantPoints := []gen.RunEndingPoint{
		{Start: at(0), Done: 5, SentBack: 1, Failed: 2, Other: 3},
		{Start: at(60), Timeout: 1},
	}
	if diff := cmp.Diff(wantPoints, got.Points); diff != "" {
		t.Errorf("points (-want +got):\n%s", diff)
	}
	if len(got.Timeouts) != 1 {
		t.Fatalf("timeouts: %d", len(got.Timeouts))
	}
	o := got.Timeouts[0]
	if o.RunId != slow || o.StepKey != "look" || o.StepName != "Step look" || o.RunnerName != "alpha" ||
		o.TaskNumber == nil || o.TaskTitle == nil || *o.TaskTitle != "Fix it" || o.RunSeconds != 300 {
		t.Errorf("timeout: %+v", o)
	}
	// A project filter leaves out the chat.
	got = w.endings(gen.GetRunEndingsParams{From: at(0), To: at(120), Bucket: &bucket, Project: &w.project})
	if got.Totals.Done != 4 {
		t.Errorf("done of the project: %d", got.Totals.Done)
	}
}

func TestOnlyTheNewestTimeouts(t *testing.T) {
	w := newWorld(t)
	for i := range 22 {
		w.run(run{state: "failed", failure: "timeout", from: at(i), to: at(i + 1)})
	}
	got := w.endings(gen.GetRunEndingsParams{From: at(0), To: at(120)})
	if got.Totals.Timeout != 22 || len(got.Timeouts) != 20 || !got.Timeouts[0].EndedAt.Equal(at(22)) {
		t.Errorf("count %d, list %d, first %v", got.Totals.Timeout, len(got.Timeouts), got.Timeouts[0].EndedAt)
	}
}
