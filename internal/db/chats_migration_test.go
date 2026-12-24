// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// chatsMigration is the version of the migration that converts the chats.
const chatsMigration = 20261224104514

// chatFixture is a database from before the conversion of the chats.
type chatFixture struct {
	t     *testing.T
	url   string
	conn  *sql.DB
	goose *goose.Provider
	user  uuid.UUID
}

func newChatFixture(t *testing.T) *chatFixture {
	t.Helper()
	url := dbtest.New(t)
	conn, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), chatsMigration-1); err != nil {
		t.Fatalf("migrate to before the chats: %v", err)
	}
	f := &chatFixture{t: t, url: url, conn: conn, goose: provider}
	f.user = f.id(`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'octocat', 'https://example.com/a.png', now(), now()) RETURNING id`)
	return f
}

func (f *chatFixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.conn.ExecContext(f.t.Context(), q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

func (f *chatFixture) id(q string, args ...any) uuid.UUID {
	f.t.Helper()
	var id uuid.UUID
	if err := f.conn.QueryRowContext(f.t.Context(), q, args...).Scan(&id); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
	return id
}

func (f *chatFixture) strings(q string, args ...any) []string {
	f.t.Helper()
	rows, err := f.conn.QueryContext(f.t.Context(), q, args...)
	if err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			f.t.Fatalf("%s: %v", q, err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
	return out
}

func (f *chatFixture) upgrade() {
	f.t.Helper()
	if _, err := f.goose.UpTo(f.t.Context(), chatsMigration); err != nil {
		f.t.Fatalf("convert the chats: %v", err)
	}
}

func (f *chatFixture) project(name string, archived bool) uuid.UUID {
	f.t.Helper()
	workflowID := f.id(`INSERT INTO workflows (name, document) VALUES ($1, '{"shape":3,"steps":[{"key":"ready","name":"Ready","type":"queue","outcomes":[{"key":"ready","to":"done"}]}]}') RETURNING id`, "of "+name)
	return f.id(`INSERT INTO projects (name, repository_url, workflow_id, archived) VALUES ($1, $2, $3, $4) RETURNING id`,
		name, "https://github.com/o/"+name, workflowID, archived)
}

func (f *chatFixture) chat(title, idea, state string) uuid.UUID {
	f.t.Helper()
	return f.id(`INSERT INTO initiatives (title, idea, state, created_by_user_id, created_at, state_changed_at, updated_at)
		VALUES ($1, $2, $3, $4, '2026-01-01', '2026-02-01', '2026-03-01') RETURNING id`, title, idea, state, f.user)
}

// version saves a concept version that names the projects, in that order.
func (f *chatFixture) version(chat uuid.UUID, number int, concept string, projects ...uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := f.id(`INSERT INTO initiative_versions (initiative_id, version, concept, acceptance_criteria, out_of_scope, cost_text, sha256, created_at)
		VALUES ($1, $2, $3, '{criterion}', '{}', '', sha256('x'), '2026-01-02') RETURNING id`, chat, number, concept)
	for _, p := range projects {
		f.exec(`INSERT INTO initiative_version_projects (version_id, project_id) VALUES ($1, $2)`, id, p)
	}
	f.exec(`UPDATE initiatives SET current_version = $2 WHERE id = $1`, chat, number)
	return id
}

func (f *chatFixture) task(project uuid.UUID, chat uuid.UUID, parent *uuid.UUID) uuid.UUID {
	f.t.Helper()
	return f.id(`INSERT INTO tasks (project_id, title, state, created_by, created_by_user_id, initiative_id, parent_task_id)
		VALUES ($1, 'work', 'new', 'user', $2, $3, $4) RETURNING id`, project, f.user, chat, parent)
}

// texts is everything a converted chat may hold its texts in.
const textsOfTasksAndMessages = `SELECT description FROM tasks UNION ALL SELECT title FROM tasks
	UNION ALL SELECT body FROM comments UNION ALL SELECT body FROM orchestrator_messages`

// TestChatsMigrationKeepsEveryText fills every text column of the chats with a
// marker of its own, in every state, with and without a project. After the
// upgrade each marker stands in a task, a comment or a message.
func TestChatsMigrationKeepsEveryText(t *testing.T) {
	t.Parallel()
	f := newChatFixture(t)
	project := f.project("p", false)

	var markers []string
	mark := func(column, chat string) string {
		m := "[" + column + " of " + chat + "]"
		markers = append(markers, m)
		return m
	}
	states := []string{"asking", "concept_ready", "approved", "building", "waiting_for_owner", "live", "failed", "canceled"}
	for _, state := range states {
		for _, withProject := range []bool{true, false} {
			name := fmt.Sprintf("%s %t", state, withProject)
			chat := f.chat(mark("title", name), mark("idea", name), state)

			// A round of questions, answered.
			round := f.id(`INSERT INTO initiative_rounds (initiative_id, number, decide_all_open, answered_at, answered_by_user_id)
				VALUES ($1, 1, true, now(), $2) RETURNING id`, chat, f.user)
			f.exec(`INSERT INTO initiative_questions (round_id, question_id, position, title, body, recommended, kind, options,
					recommended_options, answer, selected, decide_yourself)
				VALUES ($1, 'q1', 0, $2, $3, $4, 'single', jsonb_build_array(jsonb_build_object('label', $5::text, 'description', $6::text)),
					ARRAY[$7::text], $8, ARRAY[$9::text], true)`,
				round, mark("question title", name), mark("question body", name), mark("recommendation", name),
				mark("option label", name), mark("option description", name), mark("recommended option", name),
				mark("answer", name), mark("selection", name))

			// Two versions of a concept, the first with a change request. Only a
			// concept names projects.
			var projects []uuid.UUID
			if withProject {
				projects = []uuid.UUID{project}
			}
			for n := 1; n <= 2; n++ {
				v := fmt.Sprintf("%s v%d", name, n)
				if !withProject {
					continue
				}
				id := f.version(chat, n, mark("concept", v), projects...)
				f.exec(`UPDATE initiative_versions SET acceptance_criteria = ARRAY[$2::text, $3], out_of_scope = ARRAY[$4::text], cost_text = $5 WHERE id = $1`,
					id, mark("criterion 1", v), mark("criterion 2", v), mark("exclusion", v), mark("cost", v))
				if n == 1 {
					f.exec(`INSERT INTO initiative_rounds (initiative_id, number, version_id, change_request, change_requested_at)
						VALUES ($1, 2, $2, $3, now())`, chat, id, mark("change request", name))
				}
			}
			f.exec(`INSERT INTO initiative_messages (initiative_id, body, created_by_user_id) VALUES ($1, $2, $3)`,
				chat, mark("message", name), f.user)
			f.exec(`INSERT INTO initiative_turns (initiative_id, trigger, state, comment, failure_detail) VALUES ($1, 'message', 'failed', $2, $3)`,
				chat, mark("turn comment", name), mark("turn failure", name))
			f.exec(`UPDATE initiatives SET working_state = $2 WHERE id = $1`, chat, mark("working state", name))
		}
	}

	f.upgrade()

	all := strings.Join(f.strings(textsOfTasksAndMessages), "\n")
	for _, m := range markers {
		if !strings.Contains(all, m) {
			t.Errorf("%s is lost", m)
		}
	}
}

// TestChatsMigrationClosesOpenTurns checks that a turn that waits or runs
// during the upgrade fails, and says why.
func TestChatsMigrationClosesOpenTurns(t *testing.T) {
	t.Parallel()
	f := newChatFixture(t)
	for _, state := range []string{"pending", "running"} {
		f.exec(`INSERT INTO initiative_turns (initiative_id, trigger, state) VALUES ($1, 'message', $2)`,
			f.chat(state, "i", "asking"), state)
	}

	f.upgrade()

	got := f.strings(`SELECT state || ': ' || failure_detail FROM initiative_turns`)
	want := []string{"failed: The upgrade converted the chat.", "failed: The upgrade converted the chat."}
	if !slices.Equal(got, want) {
		t.Errorf("turns = %q, want %q", got, want)
	}
}

// TestChatsMigrationMapsStates checks what each state of a chat with a project
// becomes.
func TestChatsMigrationMapsStates(t *testing.T) {
	t.Parallel()
	tests := []struct {
		chat, task, entry string
		stay, seen        bool
	}{
		{"asking", "backlog", "research", true, false},
		{"concept_ready", "backlog", "concept_approval", true, false},
		{"approved", "done", "", false, true},
		{"building", "done", "", false, true},
		{"waiting_for_owner", "done", "", false, true},
		{"live", "done", "", false, true},
		{"failed", "canceled", "", false, false},
		{"canceled", "canceled", "", false, false},
	}
	f := newChatFixture(t)
	project := f.project("p", false)
	f.exec(`UPDATE projects SET default_ask_level = 'owner_decisions'`)
	chats := map[string]uuid.UUID{}
	for _, tt := range tests {
		chats[tt.chat] = f.chat(tt.chat, "idea", tt.chat)
		f.version(chats[tt.chat], 1, "concept", project)
	}
	f.upgrade()

	for _, tt := range tests {
		var got struct {
			state, entry, createdBy, priority, ask, builtin string
			stays                                           int
			seen, times, branch                             bool
		}
		err := f.conn.QueryRowContext(t.Context(), `SELECT t.state, COALESCE(t.entry_step_key, ''), t.created_by, t.priority, t.ask_level, w.builtin,
				(SELECT count(*) FROM task_stays s WHERE s.task_id = t.id AND s.ended_at IS NULL AND s.state = 'backlog'),
				t.done_acknowledged_at IS NOT NULL,
				t.created_at = '2026-01-01' AND t.state_changed_at = '2026-02-01' AND t.created_by_user_id = $2,
				t.branch = 'windkraft/' || t.number
			FROM tasks t JOIN workflows w ON w.id = t.workflow_id WHERE t.id = $1`, chats[tt.chat], f.user).
			Scan(&got.state, &got.entry, &got.createdBy, &got.priority, &got.ask, &got.builtin, &got.stays, &got.seen, &got.times, &got.branch)
		if err != nil {
			t.Fatalf("%s: %v", tt.chat, err)
		}
		if got.state != tt.task || got.entry != tt.entry || (got.stays == 1) != tt.stay || got.seen != tt.seen {
			t.Errorf("%s became %+v, want %+v", tt.chat, got, tt)
		}
		if got.createdBy != "user" || got.priority != "normal" || got.ask != "owner_decisions" || got.builtin != "concept" || !got.times || !got.branch {
			t.Errorf("%s has the fields %+v", tt.chat, got)
		}
	}
}

// TestChatsMigrationPicksTheProject checks which project the task of a chat gets
// and what the description holds.
func TestChatsMigrationPicksTheProject(t *testing.T) {
	t.Parallel()
	f := newChatFixture(t)
	old, first, second := f.project("old", true), f.project("first", false), f.project("second", false)

	several := f.chat("several", "idea", "live")
	f.version(several, 1, "concept", old, second, first)
	archived := f.chat("archived", "idea", "live")
	f.version(archived, 1, "concept", old)
	onlyTask := f.chat("only a task", "the idea", "building")
	f.task(second, onlyTask, nil)
	f.task(first, onlyTask, nil)
	none := f.chat("none", "idea", "asking")
	f.upgrade()

	for chat, want := range map[uuid.UUID]uuid.UUID{several: second, archived: old, onlyTask: second} {
		if got := f.id(`SELECT project_id FROM tasks WHERE id = $1`, chat); got != want {
			t.Errorf("chat %s has the project %s, want %s", chat, got, want)
		}
	}
	got := f.strings(`SELECT description FROM tasks WHERE id = ANY(ARRAY[$1::uuid, $2::uuid]) ORDER BY title`, onlyTask, several)
	want := []string{"the idea", "concept\n\n## Acceptance criteria\n\n- criterion\n\n## Projects\n\n- old\n- second\n- first"}
	if !slices.Equal(got, want) {
		t.Errorf("descriptions = %q, want %q", got, want)
	}
	if n := f.strings(`SELECT id::text FROM tasks WHERE id = $1`, none); len(n) != 0 {
		t.Error("a chat without a project became a task")
	}
	if got := f.strings(`SELECT body FROM orchestrator_messages ORDER BY write_order`); len(got) != 2 ||
		!strings.HasPrefix(got[0], "From the chat \"none\" (chat 4)\nidea") {
		t.Errorf("messages = %q", got)
	}
}

// TestChatsMigrationKeepsOrderAndAuthor checks that comments, which are listed
// by id, stand in the order of their times.
func TestChatsMigrationKeepsOrderAndAuthor(t *testing.T) {
	t.Parallel()
	f := newChatFixture(t)
	project := f.project("p", false)
	chat := f.chat("chat", "idea", "building")
	f.version(chat, 1, "first concept", project)
	f.version(chat, 2, "second concept", project)
	f.exec(`UPDATE initiatives SET approved_version = 2, approved_sha256 = sha256('x'), approved_by_user_id = $2, approved_at = '2026-01-05 00:00+00' WHERE id = $1`, chat, f.user)
	// A round at the moment of the first concept, answered before a message.
	round := f.id(`INSERT INTO initiative_rounds (initiative_id, number, created_at, answered_at, answered_by_user_id)
		VALUES ($1, 1, '2026-01-02', '2026-01-03', $2) RETURNING id`, chat, f.user)
	f.exec(`INSERT INTO initiative_questions (round_id, question_id, position, title, body, answer) VALUES ($1, 'q', 0, 'title', 'body', 'yes')`, round)
	// 60 messages in one millisecond.
	f.exec(`INSERT INTO initiative_messages (initiative_id, body, created_by_user_id, created_at)
		SELECT $1, 'message ' || n, $2, '2026-01-04' FROM generate_series(1, 60) n ORDER BY n`, chat, f.user)
	f.upgrade()
	f.exec(`INSERT INTO comments (task_id, kind, user_id, body) VALUES ($1, 'comment', $2, 'after the upgrade')`, chat, f.user)

	got := f.strings(`SELECT kind || ' ' || COALESCE(step_name, '-') || ' ' || (user_id IS NOT NULL) || ' ' || split_part(body, E'\n', 1)
		FROM comments WHERE task_id = $1 ORDER BY id`, chat)
	want := []string{
		"comment - true idea",
		"result Chat false Questions, round 1",
		"result Chat false Concept version 1",
		"comment - true Answers, round 1",
	}
	for n := 1; n <= 60; n++ {
		want = append(want, fmt.Sprintf("comment - true message %d", n))
	}
	want = append(want,
		"system - false octocat approved version 2 of the concept on 2026-01-05 00:00 UTC. Hash: "+
			"2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881",
		"system - false The upgrade converted chat 1, which was in the state building.",
		"comment - true after the upgrade")
	if !slices.Equal(got, want) {
		t.Errorf("comments =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if byWrite := f.strings(`SELECT id::text FROM comments ORDER BY write_order`); !slices.Equal(byWrite, f.strings(`SELECT id::text FROM comments ORDER BY id`)) {
		t.Error("the write order differs from the order of the ids")
	}
}

// TestChatsMigrationCutsNothing fills the limits. A text over the limit of a
// comment or a message continues in the next one.
func TestChatsMigrationCutsNothing(t *testing.T) {
	t.Parallel()
	f := newChatFixture(t)
	project := f.project("p", false)
	long := strings.Repeat("ü", 100000)

	full := f.chat("full", "idea", "concept_ready")
	f.version(full, 1, long, project)
	questions := f.chat(strings.Repeat("t", 200), "idea", "asking")
	round := f.id(`INSERT INTO initiative_rounds (initiative_id, number) VALUES ($1, 1) RETURNING id`, questions)
	f.exec(`INSERT INTO initiative_questions (round_id, question_id, position, title, body, recommended, kind, options)
		SELECT $1, 'q' || n, n, repeat('é', 200), repeat('ß', 4000), repeat('ö', 4000), 'single',
			(SELECT jsonb_agg(jsonb_build_object('label', 'l' || o, 'description', repeat('ä', 500))) FROM generate_series(1, 10) o)
		FROM generate_series(1, 20) n`, round)
	f.upgrade()

	var description string
	if err := f.conn.QueryRowContext(t.Context(), `SELECT description FROM tasks WHERE id = $1`, full).Scan(&description); err != nil {
		t.Fatal(err)
	}
	if description != long {
		t.Error("the description is not the concept alone")
	}
	if got := f.strings(`SELECT body FROM comments WHERE task_id = $1 AND body LIKE '## Acceptance criteria%'`, full); len(got) != 1 {
		t.Errorf("%d comments hold the sections, want 1", len(got))
	}
	parts := f.strings(`SELECT body FROM orchestrator_messages ORDER BY write_order`)
	from := "From the chat \"" + strings.Repeat("t", 200) + "\" (chat 2)\n"
	var text strings.Builder
	for _, p := range parts {
		if !strings.HasPrefix(p, from) || utf8.RuneCountInString(p) > 100000 {
			t.Fatalf("a message of %d characters starts %q", utf8.RuneCountInString(p), p[:20])
		}
		text.WriteString(strings.TrimPrefix(p, from))
	}
	for r, want := range map[string]int{"é": 20 * 200, "ß": 20 * 4000, "ö": 20 * 4000, "ä": 20 * 10 * 500} {
		if got := strings.Count(text.String(), r); got != want {
			t.Errorf("%d of %q, want %d", got, r, want)
		}
	}
	if len(parts) < 3 {
		t.Errorf("%d messages, the round needs two", len(parts))
	}
}

func TestChatsMigrationSetsParents(t *testing.T) {
	t.Parallel()
	f := newChatFixture(t)
	project := f.project("p", false)
	chat := f.chat("chat", "idea", "building")
	f.version(chat, 1, "concept", project)
	without := f.task(project, chat, nil)
	with := f.task(project, chat, &without)
	f.upgrade()

	for task, want := range map[uuid.UUID]uuid.UUID{without: chat, with: without} {
		if got := f.id(`SELECT parent_task_id FROM tasks WHERE id = $1`, task); got != want {
			t.Errorf("task %s has the parent %s, want %s", task, got, want)
		}
	}
	got := f.strings(`SELECT body FROM comments WHERE task_id = $1 AND kind = 'system'`, chat)
	if len(got) != 1 || !strings.HasSuffix(got[0], "Projects of the concept: p\n\nTasks of the chat: 1, 2") {
		t.Errorf("the comment about the conversion = %q", got)
	}
}

// TestChatsMigrationWorkflow converts with each way the workflow Concept may
// exist, then installs the workflows of the release.
func TestChatsMigrationWorkflow(t *testing.T) {
	t.Parallel()
	const queue = `'{"shape":3,"steps":[{"key":"ready","name":"Ready","type":"queue","outcomes":[{"key":"ready","to":"done"}]}]}'`
	for name, setup := range map[string]string{
		"no row":                 "",
		"a row from Install":     `INSERT INTO workflows (name, builtin, document) VALUES ('Concept', 'concept', ` + queue + `)`,
		"a workflow of a person": `INSERT INTO workflows (name, document) VALUES ('Concept', ` + queue + `)`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newChatFixture(t)
			project := f.project("p", false)
			chat := f.chat("chat", "idea", "asking")
			f.version(chat, 1, "concept", project)
			if setup != "" {
				f.exec(setup)
			}
			f.upgrade()
			pool, err := db.Connect(t.Context(), f.url)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			if err := workflow.Install(context.WithoutCancel(t.Context()), pool, slog.New(slog.DiscardHandler), "dev"); err != nil {
				t.Fatalf("install: %v", err)
			}
			got := f.strings(`SELECT name || ' ' || (revision_id IS NOT NULL) FROM workflows WHERE builtin = 'concept'`)
			if !slices.Equal(got, []string{"Concept true"}) {
				t.Errorf("built-in workflows = %q", got)
			}
			if got := f.strings(`SELECT w.builtin FROM tasks t JOIN workflows w ON w.id = t.workflow_id`); !slices.Equal(got, []string{"concept"}) {
				t.Errorf("the task names %q", got)
			}
		})
	}
}

func TestChatsMigrationOfAnEmptyDatabase(t *testing.T) {
	t.Parallel()
	f := newChatFixture(t)
	f.upgrade()
	for _, q := range []string{`SELECT id::text FROM workflows WHERE builtin = 'concept'`, `SELECT id::text FROM tasks`} {
		if got := f.strings(q); len(got) != 0 {
			t.Errorf("%s: %q", q, got)
		}
	}
}

// TestChatsMigrationLeavesTheOldServerReading checks what the server of the
// release before may still do while it runs against the new schema.
func TestChatsMigrationLeavesTheOldServerReading(t *testing.T) {
	t.Parallel()
	f := newChatFixture(t)
	f.chat("chat", "idea", "asking")
	f.upgrade()

	for _, table := range []string{"initiatives", "initiative_versions", "initiative_version_projects", "initiative_rounds", "initiative_questions", "initiative_messages"} {
		for _, q := range []string{"INSERT INTO " + table + " DEFAULT VALUES", "UPDATE " + table + " SET created_at = now()"} {
			_, err := f.conn.ExecContext(t.Context(), q)
			if err == nil || !strings.Contains(err.Error(), "takes no more writes") {
				t.Errorf("%s: %v", q, err)
			}
		}
		f.exec("SELECT count(*) FROM " + table)
	}
	f.exec(`SELECT initiative_id FROM tasks`)
	f.exec(`SELECT initiative_turns, initiative_run FROM settings`)
}
