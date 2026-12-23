// SPDX-License-Identifier: Elastic-2.0

package notify_test

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
)

type secretWorld struct {
	*world
	runner, run, turn uuid.UUID
	channel           *fake
	reports           *engine.ReportsHandler
	service           *notify.Service
}

// newSecretWorld is a runner with a run of the task and a turn of a chat, and the engine on it.
func newSecretWorld(t *testing.T) *secretWorld {
	t.Helper()
	w := &secretWorld{world: newWorld(t), channel: &fake{results: []notify.Result{{OK: true}}}}
	w.runner = w.insert(`INSERT INTO runners (name, enabled, token_hash) VALUES ('build-01', true, sha256('r'::bytea)) RETURNING id`)
	session := w.insert(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
		VALUES ($1, 'implement', 'Implement', $2, 'p', 'claude', 'm') RETURNING id`, w.task, w.runner)
	w.run = w.insert(`INSERT INTO runs (session_id, attempt, state) VALUES ($1, 1, 'running') RETURNING id`, session)
	user := w.user()
	chat := w.insert(`INSERT INTO initiatives (title, idea, state, created_by_user_id) VALUES ('c', 'idea', 'asking', $1) RETURNING id`, user)
	turn := w.insert(`INSERT INTO sessions (initiative_id, step_key, step_name, runner_id, account, agent_type, model)
		VALUES ($1, 'refine', 'Refine', $2, 'p', 'claude', 'm') RETURNING id`, chat, w.runner)
	w.turn = w.insert(`INSERT INTO runs (session_id, attempt, state) VALUES ($1, 1, 'running') RETURNING id`, turn)
	w.service = w.world.service(w.channel)
	t.Cleanup(func() { w.service.Close(t.Context()) })
	svc := engine.NewService(engine.Options{Pool: w.pool, Bus: events.NewMemory(), Logger: slog.New(slog.DiscardHandler), Notify: notifyOnly{w.service}})
	w.reports = svc.Reports()
	return w
}

// notifyOnly stores notifications and never starts the worker.
type notifyOnly struct{ *notify.Service }

func (notifyOnly) Wake() {}

func (w *secretWorld) catch(run uuid.UUID, source, name string) {
	w.t.Helper()
	if err := w.reports.SecretCaught(w.t.Context(), w.runner, run, engine.SecretCatch{Place: "output", Source: source, Name: name}); err != nil {
		w.t.Fatalf("SecretCaught: %v", err)
	}
}

func (w *secretWorld) text(sql string) string {
	w.t.Helper()
	var s string
	if err := w.pool.QueryRow(w.t.Context(), sql).Scan(&s); err != nil {
		w.t.Fatalf("%q: %v", sql, err)
	}
	return s
}

func TestACaughtSecretWritesACommentAndTellsTheOwner(t *testing.T) {
	t.Parallel()
	w := newSecretWorld(t)
	w.catch(w.run, "github_login", "")
	w.catch(w.run, "github_login", "") // The runner may say it again.

	if n := w.count(`SELECT count(*) FROM comments WHERE kind = 'system' AND code = 'secret_caught'`); n != 1 {
		t.Errorf("comments = %d, want 1", n)
	}
	if body := w.text(`SELECT body FROM comments`); !strings.Contains(body, "GitHub login of the runner build-01") {
		t.Errorf("comment = %q", body)
	}
	if n := w.count(`SELECT count(*) FROM notifications WHERE reason = 'secret_caught' AND audience = 'person' AND level = 'urgent' AND task_id IS NOT NULL`); n != 1 {
		t.Errorf("notifications = %d, want 1", n)
	}
	if state := w.text(`SELECT state FROM tasks`); state != "new" {
		t.Errorf("state = %q, a catch must not change it", state)
	}
}

func TestTheTokenOfARunIsOnlyACommentAndAForeignRunnerIsIgnored(t *testing.T) {
	t.Parallel()
	w := newSecretWorld(t)
	if err := w.reports.SecretCaught(t.Context(), uuid.New(), w.run, engine.SecretCatch{Place: "output", Source: "pattern", Name: "npm token"}); err != nil {
		t.Fatal(err)
	}
	if n := w.count(`SELECT count(*) FROM comments`) + w.count(`SELECT count(*) FROM notifications`); n != 0 {
		t.Fatalf("a foreign runner wrote %d rows", n)
	}
	w.catch(w.run, "run_token", "")
	w.catch(w.turn, "run_token", "")
	if c, n := w.count(`SELECT count(*) FROM comments`), w.count(`SELECT count(*) FROM notifications`); c != 1 || n != 0 {
		t.Errorf("comments %d, notifications %d, want 1 and 0", c, n)
	}
}

func TestACaughtSecretOfARunWithoutATaskReachesTheWebhook(t *testing.T) {
	t.Parallel()
	w := newSecretWorld(t)
	w.webhook(w.user(), true)
	w.catch(w.turn, "variable", "DB_PASSWORD")
	w.catch(w.turn, "variable", "DB_PASSWORD")
	if err := w.service.Expand(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := w.service.SendDue(t.Context()); err != nil {
		t.Fatal(err)
	}
	sent := w.channel.notes
	if len(sent) != 1 {
		t.Fatalf("sent = %d, want 1", len(sent))
	}
	body, err := notify.Body("id", sent[0].Notification)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	secret, _ := got["secret"].(map[string]any)
	if got["reason"] != "secret_caught" || got["task"] != nil || secret["source"] != "variable" || secret["name"] != "DB_PASSWORD" || secret["runner"] != "build-01" {
		t.Errorf("body = %s", body)
	}
	if strings.Contains(string(body), "run_id") {
		t.Errorf("the body holds the run: %s", body)
	}
}
