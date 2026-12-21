// SPDX-License-Identifier: Elastic-2.0

package db_test

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
)

// TestSessionOwnerCheck checks that a session has exactly one owner: a task, an
// initiative or a message.
func TestSessionOwnerCheck(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, dbtest.NewMigrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	for _, q := range []string{
		`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'octocat', 'https://example.com/a.png', now(), now())`,
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`,
		`INSERT INTO tasks (project_id, title, state, created_by, created_by_user_id) SELECT p.id, 't', 'new', 'user', u.id FROM projects p, users u`,
		`INSERT INTO initiatives (title, idea, state, created_by_user_id) SELECT 'i', 'idea', 'asking', id FROM users`,
		`INSERT INTO messages (body, created_by_user_id) SELECT 'm', id FROM users`,
		`INSERT INTO agent_profiles (name, agent_type, model) VALUES ('a', 'claude', 'sonnet')`,
		`INSERT INTO runners (name, account, token_hash) VALUES ('r', 'personal', decode(repeat('ab', 32), 'hex'))`,
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	insert := func(task, initiative, message string) error {
		_, err := conn.Exec(ctx, `INSERT INTO sessions (task_id, initiative_id, message_id, step_key, step_name, runner_id, agent_profile, agent_type, model, arguments)
			SELECT `+task+`, `+initiative+`, `+message+`, 'k', 'K', r.id, 'a', 'claude', 'sonnet', '{}' FROM runners r`)
		return err
	}
	const (
		task       = "(SELECT id FROM tasks)"
		initiative = "(SELECT id FROM initiatives)"
		message    = "(SELECT id FROM messages)"
	)
	tests := []struct {
		name                       string
		task, initiative, messageV string
		ok                         bool
	}{
		{"a task", task, "NULL", "NULL", true},
		{"an initiative", "NULL", initiative, "NULL", true},
		{"a message", "NULL", "NULL", message, true},
		{"no owner", "NULL", "NULL", "NULL", false},
		{"a task and an initiative", task, initiative, "NULL", false},
		{"a task and a message", task, "NULL", message, false},
		{"an initiative and a message", "NULL", initiative, message, false},
		{"all three", task, initiative, message, false},
	}
	for i, tt := range tests {
		err := insert(tt.task, tt.initiative, tt.messageV)
		if tt.ok && err != nil {
			t.Errorf("%d %s: %v", i, tt.name, err)
		}
		if !tt.ok && err == nil {
			t.Errorf("%d %s: the database took a session with the wrong owners", i, tt.name)
		}
		// A refused statement ends no transaction: the connection is in autocommit.
	}
	// One alive session per message and step.
	if err := insert("NULL", "NULL", message); err == nil {
		t.Error("two alive sessions of one message and step were accepted")
	}
}

// TestMessageLinkCheck checks that the action of a message matches what it links to.
func TestMessageLinkCheck(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, dbtest.NewMigrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	for _, q := range []string{
		`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES (uuidv7(), 1, 'octocat', 'https://example.com/a.png', now(), now())`,
		`INSERT INTO workflows (name, document) VALUES ('w', '{"shape":1,"steps":[{"key":"plan"}]}')`,
		`INSERT INTO projects (name, repository_url, workflow_id) SELECT 'p', 'https://github.com/o/r', id FROM workflows`,
		`INSERT INTO tasks (project_id, title, state, created_by, created_by_user_id) SELECT p.id, 't', 'new', 'user', u.id FROM projects p, users u`,
		`INSERT INTO initiatives (title, idea, state, created_by_user_id) SELECT 'i', 'idea', 'asking', id FROM users`,
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	insert := func(state, action, task, initiative string) error {
		_, err := conn.Exec(ctx, `INSERT INTO messages (body, created_by_user_id, state, action, task_id, initiative_id)
			SELECT 'm', u.id, '`+state+`', `+action+`, `+task+`, `+initiative+` FROM users u`)
		return err
	}
	const (
		task       = "(SELECT id FROM tasks)"
		initiative = "(SELECT id FROM initiatives)"
	)
	tests := []struct {
		name                          string
		state, action, task, initiati string
		ok                            bool
	}{
		{"pending", "pending", "NULL", "NULL", "NULL", true},
		{"failed", "failed", "NULL", "NULL", "NULL", true},
		{"a task", "sorted", "'task'", task, "NULL", true},
		{"a chat", "sorted", "'chat'", "NULL", initiative, true},
		{"a continue", "sorted", "'continue'", "NULL", initiative, true},
		{"a task without a task", "sorted", "'task'", "NULL", "NULL", false},
		{"a task with a chat", "sorted", "'task'", task, initiative, false},
		{"a chat with a task", "sorted", "'chat'", task, "NULL", false},
		{"a chat without a chat", "sorted", "'chat'", "NULL", "NULL", false},
		{"a link without an action", "pending", "NULL", task, "NULL", false},
		{"sorted without an action", "sorted", "NULL", "NULL", "NULL", false},
		{"an action that is not sorted", "pending", "'task'", task, "NULL", false},
		{"an unknown action", "sorted", "'approve'", "NULL", initiative, false},
		{"an unknown state", "done", "NULL", "NULL", "NULL", false},
	}
	for _, tt := range tests {
		err := insert(tt.state, tt.action, tt.task, tt.initiati)
		if tt.ok && err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		if !tt.ok && err == nil {
			t.Errorf("%s: the database took a message with a wrong link", tt.name)
		}
	}
}
