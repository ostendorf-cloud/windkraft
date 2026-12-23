// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// Every read of the newest run goes by the order in which the runs were
// written. The failed run is the newest one in every case.
func TestNewestRun(t *testing.T) {
	t.Parallel()
	type run struct {
		state    string
		age      time.Duration
		numbered bool
	}
	for name, runs := range map[string][2]run{
		"the clock stepped back": {
			{state: "succeeded", numbered: true},
			{state: "failed", age: time.Hour, numbered: true},
		},
		"the clock stepped back after the upgrade": {
			{state: "succeeded"},
			{state: "failed", age: time.Hour, numbered: true},
		},
		"both runs are from before the upgrade": {
			{state: "failed"},
			{state: "succeeded", age: time.Hour},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			pool, err := db.Connect(ctx, dbtest.NewMigrated(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)

			insert := func(query string, args ...any) uuid.UUID {
				t.Helper()
				var id uuid.UUID
				if err := pool.QueryRow(ctx, query+" RETURNING id", args...).Scan(&id); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
				return id
			}
			workflow := insert(`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`)
			project := insert(`INSERT INTO projects (name, repository_url, workflow_id)
				VALUES ('p', 'https://github.com/o/r', $1)`, workflow)
			runner := insert(`INSERT INTO runners (name, token_hash, enabled, deleted_at)
				VALUES ('r', sha256('r'::bytea), false, now())`)
			task := insert(`INSERT INTO tasks (project_id, title, state, step_key, step_status, runner_id, created_by)
				VALUES ($1, 't', 'active', 'plan', 'waiting', $2, 'agent')`, project, runner)
			session := insert(`INSERT INTO sessions (task_id, step_key, step_name, agent_type, model, runner_id)
				VALUES ($1, 'plan', 'Plan', 'claude', 'm', $2)`, task, runner)
			now := time.Now()
			for i, r := range runs {
				var failure *string
				if r.state == "failed" {
					failure = new("timeout")
				}
				insert(`INSERT INTO runs (session_id, attempt, state, failure, started_at, ended_at, created_at, write_order)
					VALUES ($1, $2, $3, $4, $5, $5, $5, CASE WHEN $6::boolean THEN nextval('write_order') ELSE 0 END)`,
					session, i+1, r.state, failure, now.Add(-r.age), r.numbered)
			}

			q := sqlcgen.New(pool)
			last, err := q.LastRunStateOfTask(ctx, &task)
			if err != nil {
				t.Fatal(err)
			}
			judged, err := q.NewestJudgedRunStateOfTask(ctx, &task)
			if err != nil {
				t.Fatal(err)
			}
			started, err := q.LastStartedRunStateOfTask(ctx, &task)
			if err != nil {
				t.Fatal(err)
			}
			finished, err := q.LastFinishedRunOfStep(ctx, sqlcgen.LastFinishedRunOfStepParams{TaskID: &task, StepKey: "plan"})
			if err != nil {
				t.Fatal(err)
			}
			unfinished, err := q.ListUnfinishedTasksOfRunner(ctx, runner)
			if err != nil || len(unfinished) != 1 {
				t.Fatalf("ListUnfinishedTasksOfRunner = %+v, %v", unfinished, err)
			}
			deleted, err := q.ListTasksOfDeletedRunners(ctx, 10)
			if err != nil || len(deleted) != 1 {
				t.Fatalf("ListTasksOfDeletedRunners = %+v, %v", deleted, err)
			}

			var failure string
			if finished.Failure != nil {
				failure = *finished.Failure
			}
			got := map[string]string{
				"LastRunStateOfTask":          last,
				"NewestJudgedRunStateOfTask":  judged,
				"LastStartedRunStateOfTask":   started,
				"LastFinishedRunOfStep":       failure,
				"ListUnfinishedTasksOfRunner": unfinished[0].LastRunState,
				"ListTasksOfDeletedRunners":   deleted[0].LastRunState,
			}
			want := map[string]string{
				"LastRunStateOfTask":          "failed",
				"NewestJudgedRunStateOfTask":  "failed",
				"LastStartedRunStateOfTask":   "failed",
				"LastFinishedRunOfStep":       "timeout",
				"ListUnfinishedTasksOfRunner": "failed",
				"ListTasksOfDeletedRunners":   "failed",
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("newest run (-want +got):\n%s", diff)
			}
		})
	}
}
