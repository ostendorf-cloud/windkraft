// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"database/sql"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// upgradedChats is a server that starts on a database with chats that wait for
// an approval, one per title.
func upgradedChats(t *testing.T, titles ...string) *schedEnv {
	t.Helper()
	url := dbtest.New(t)
	conn, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	migrations, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("../../db/migrations"))
	if err != nil {
		t.Fatal(err)
	}
	// The version of the migration that converts the chats.
	const chats = 20261224104514
	if _, err := migrations.UpTo(t.Context(), chats-1); err != nil {
		t.Fatalf("migrate to before the chats: %v", err)
	}
	for _, title := range titles {
		if _, err := conn.ExecContext(t.Context(), `WITH u AS (
				INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
				VALUES (uuidv7(), 2, 'octocat', 'https://example.com/a.png', now(), now())
				ON CONFLICT (github_id) DO UPDATE SET updated_at = now() RETURNING id),
			w AS (
				INSERT INTO workflows (name, document)
				VALUES ('of ' || $1::text, '{"shape":3,"steps":[{"key":"ready","name":"Ready","type":"queue","outcomes":[{"key":"ready","to":"done"}]}]}') RETURNING id),
			p AS (
				INSERT INTO projects (name, repository_url, workflow_id)
				SELECT $1::text, 'https://github.com/example/' || $1::text, id FROM w RETURNING id),
			c AS (
				INSERT INTO initiatives (title, idea, state, created_by_user_id, current_version)
				SELECT $1::text, 'idea', 'concept_ready', id, 1 FROM u RETURNING id),
			v AS (
				INSERT INTO initiative_versions (initiative_id, version, concept, acceptance_criteria, out_of_scope, cost_text, sha256)
				SELECT id, 1, 'The concept.', '{criterion}', '{}', '', sha256('x') FROM c RETURNING id)
			INSERT INTO initiative_version_projects (version_id, project_id) SELECT v.id, p.id FROM v, p`, title); err != nil {
			t.Fatalf("chat %s: %v", title, err)
		}
	}
	if _, err := migrations.Up(t.Context()); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	hub, clk := newFakeHub(), newClock()
	e := &schedEnv{env: newEnvOn(t, url, hub, clk.Now, nil, nil, nil), hub: hub, clock: clk}
	if err := workflow.Install(t.Context(), e.pool, slog.New(slog.DiscardHandler), "1.0.0"); err != nil {
		t.Fatalf("install the workflows: %v", err)
	}
	return e
}

// The upgrade starts no run. A person activates a concept task, which opens its
// approval, and only a person answers it.
func TestAnUpgradedChatStartsNothingUntilAPersonActs(t *testing.T) {
	t.Parallel()
	e := upgradedChats(t, "Invoices", "Exports")
	e.runnerOf("r1", "personal", 4, true)
	e.tick()
	tasks := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks?state=backlog", nil), http.StatusOK).Items
	if len(tasks) != 2 || len(e.hub.starts) != 0 {
		t.Fatalf("%d tasks in the backlog, %d runs started", len(tasks), len(e.hub.starts))
	}
	open := func(id uuid.UUID) gen.Task {
		t.Helper()
		e.apply(id, engine.Command{Kind: engine.CmdActivate})
		e.tick()
		task := e.getTask(id)
		if stepOf(task) != "concept_approval" || task.PendingRequest == nil || len(e.hub.starts) != 0 {
			t.Fatalf("step %q, request %v, %d runs", stepOf(task), task.PendingRequest, len(e.hub.starts))
		}
		return task
	}

	approved := open(tasks[0].Id)
	expectProblem(t, e.withToken(http.MethodPost, respondPath(approved), answer(approved, "approve")), http.StatusForbidden, gen.SessionRequired)
	done := decode[gen.Task](t, e.do(http.MethodPost, respondPath(approved), answer(approved, "approve")), http.StatusOK)
	if done.State != gen.TaskStateDone {
		t.Errorf("approved task = %s", done.State)
	}

	rejected := open(tasks[1].Id)
	body := answer(rejected, "reject")
	got := decode[gen.Task](t, e.do(http.MethodPost, respondPath(rejected), body), http.StatusOK)
	if stepOf(got) != "concept" {
		t.Errorf("rejected task is at %q", stepOf(got))
	}
}

// convertedChat leaves a task as the upgrade leaves a converted chat: the
// chat has the ID of the task and takes no more writes.
func (e *schedEnv) convertedChat(task uuid.UUID) {
	e.t.Helper()
	e.exec("ALTER TABLE initiatives DISABLE TRIGGER USER")
	e.exec(`INSERT INTO initiatives (id, title, idea, state, created_by_user_id) VALUES ($1, 'c', 'idea', 'asking', $2)`, task, e.user.ID)
	e.exec("ALTER TABLE initiatives ENABLE TRIGGER USER")
}

// oldTurnRun is the run of a turn of a converted chat, with its usage.
func (e *schedEnv) oldTurnRun(chat, runner uuid.UUID, state string) uuid.UUID {
	e.t.Helper()
	var run uuid.UUID
	if err := e.pool.QueryRow(e.t.Context(), `WITH s AS (
			INSERT INTO sessions (initiative_id, step_key, step_name, runner_id, account, agent_type, model)
			VALUES ($1, 'concept', 'Concept', $2, 'personal', 'claude', 'm') RETURNING id)
		INSERT INTO runs (session_id, attempt, state, started_at, ended_at, account, usage_requests, usage_costed_requests, usage_cost_micros)
		SELECT id, 1, $3::text, now(), CASE WHEN $3::text = 'succeeded' THEN now() END, 'personal', 1, 1, 2000000 FROM s RETURNING id`, chat, runner, state).Scan(&run); err != nil {
		e.t.Fatalf("turn run: %v", err)
	}
	return run
}

// A turn that was live during the upgrade is closed however its run ends. Its
// usage stays, and nothing starts it again.
func TestATurnThatWasLiveDuringTheUpgradeIsClosed(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		state, want string
		end         func(e *schedEnv, runner, run uuid.UUID)
	}{
		"ends": {"running", "stopped", func(e *schedEnv, _, run uuid.UUID) {
			result := `{"outcome":"concept","comment":"c","working_state":"w"}`
			zero := 0
			if err := e.svc.Reports().RunFinished(e.t.Context(), run, engine.RunFinished{ExitCode: &zero, Result: &result}); err != nil {
				e.t.Fatalf("RunFinished: %v", err)
			}
		}},
		"is lost": {"running", "lost", func(e *schedEnv, _, run uuid.UUID) {
			e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
			if err := e.svc.LoseRun(e.t.Context(), run, "The runner was away for too long.", engine.LossRunnerAway); err != nil {
				e.t.Fatalf("LoseRun: %v", err)
			}
		}},
		"is refused": {"starting", "lost", func(e *schedEnv, runner, run uuid.UUID) {
			if !e.refuse(runner, run, "the plugin is not loaded") {
				e.t.Fatal("the refusal was not accepted")
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			runner := e.runnerOf("r1", "personal", 2, true)
			task := e.newTask(project.Id, "Invoices")
			e.convertedChat(task.Id)
			run := e.oldTurnRun(task.Id, runner, c.state)

			c.end(e, runner, run)

			var state string
			var ended bool
			var cost int64
			if err := e.pool.QueryRow(t.Context(), `SELECT r.state, s.ended, r.usage_cost_micros FROM runs r JOIN sessions s ON s.id = r.session_id WHERE r.id = $1`, run).Scan(&state, &ended, &cost); err != nil {
				t.Fatal(err)
			}
			if state != c.want || !ended || cost != 2000000 {
				t.Errorf("run = %s, session ended %v, cost %d", state, ended, cost)
			}
			e.tick()
			if n := e.countRows("SELECT count(*) FROM runs r JOIN sessions s ON s.id = r.session_id WHERE s.initiative_id = $1", task.Id); n != 1 {
				t.Errorf("the chat has %d runs", n)
			}
		})
	}
}

// A session of an old turn belongs to the task of its chat: it names it, the
// filters of task and project find it, and it counts against no limit of it.
func TestSessionsOfAConvertedChatBelongToItsTask(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	other := e.project("other", w.Id)
	runner := e.runnerOf("r1", "personal", 2, true)
	task := e.newTask(project.Id, "Invoices")
	e.convertedChat(task.Id)
	e.oldTurnRun(task.Id, runner, "succeeded")

	for _, query := range []string{"", "?task_id=" + task.Id.String(), "?project_id=" + project.Id.String()} {
		list := decode[gen.SessionList](t, e.do(http.MethodGet, "/sessions"+query, nil), http.StatusOK)
		if len(list.Items) != 1 {
			t.Fatalf("%q: %d sessions", query, len(list.Items))
		}
		s := list.Items[0]
		if s.TaskId == nil || *s.TaskId != task.Id || s.TaskNumber == nil || *s.TaskNumber != task.Number ||
			len(s.Projects) != 1 || s.Projects[0].Name != "shop" {
			t.Errorf("%q: session = %+v", query, s)
		}
	}
	if list := decode[gen.SessionList](t, e.do(http.MethodGet, "/sessions?project_id="+other.Id.String(), nil), http.StatusOK); len(list.Items) != 0 {
		t.Errorf("the session is in another project: %+v", list.Items)
	}
	if l := e.getTask(task.Id).LimitsEffective; l == nil || l.UsedRuns != 0 || l.UsedCostUsd != 0 {
		t.Errorf("limits = %+v", l)
	}
}

// The chats are gone from the API.
func TestTheChatsHaveNoPaths(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/initiatives"},
		{http.MethodPost, "/initiatives"},
		{http.MethodGet, "/initiatives/" + uuid.NewString()},
	} {
		if rec := e.do(c.method, c.path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d", c.method, c.path, rec.Code)
		}
	}
}
