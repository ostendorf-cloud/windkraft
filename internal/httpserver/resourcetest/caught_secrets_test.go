// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// catch lets a new run of the runner report a secret and returns the ID of the
// open item of this login. A nil task is a run that belongs to no task.
func (e *env) catch(runner uuid.UUID, task *uuid.UUID, source, name string) uuid.UUID {
	e.t.Helper()
	one := func(sql string, args ...any) uuid.UUID {
		var id uuid.UUID
		if err := e.pool.QueryRow(e.t.Context(), sql, args...).Scan(&id); err != nil {
			e.t.Fatalf("%q: %v", sql, err)
		}
		return id
	}
	// A run without a task is the sorting of a message.
	var message *uuid.UUID
	if task == nil {
		message = new(one(`INSERT INTO messages (body, created_by_user_id) VALUES ('c', $1) RETURNING id`, e.user.ID))
	}
	session := one(`INSERT INTO sessions (task_id, message_id, step_key, step_name, runner_id, account, agent_type, model, ended)
		VALUES ($1, $2, 'research', 'Research', $3, 'p', 'claude', 'm', true) RETURNING id`, task, message, runner)
	run := one(`INSERT INTO runs (session_id, attempt, state) VALUES ($1, 1, 'running') RETURNING id`, session)
	if err := e.svc.Reports().SecretCaught(e.t.Context(), runner, run, engine.SecretCatch{Place: "output", Source: source, Name: name}); err != nil {
		e.t.Fatalf("SecretCaught: %v", err)
	}
	return one(`SELECT id FROM caught_secrets WHERE runner_id = $1 AND source = $2 AND name = $3 AND closed_at IS NULL`, runner, source, name)
}

func TestInboxOrdersTasksAndCaughtSecretsTogether(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	runner := e.runner("build-01")
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	waiting := func(priority string, minutes int) uuid.UUID {
		task := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": priority, "priority": priority}), http.StatusCreated)
		e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
		e.outcome(task.Id, engine.Command{Kind: engine.CmdOutcome, Outcome: "no_questions"})
		e.exec(`UPDATE tasks SET attention_at = $2 WHERE id = $1`, task.Id, base.Add(time.Duration(minutes)*time.Minute))
		return task.Id
	}
	urgentOld, urgentNew := waiting("urgent", 0), waiting("urgent", 20)
	high, normal, low := waiting("high", 0), waiting("normal", 0), waiting("low", 0)

	secret := func(task *uuid.UUID, name string, minutes int) uuid.UUID {
		id := e.catch(runner, task, "variable", name)
		e.exec(`UPDATE caught_secrets SET caught_at = $2 WHERE id = $1`, id, base.Add(time.Duration(minutes)*time.Minute))
		return id
	}
	withoutTask := secret(nil, "A", 10)
	withTask := secret(&low, "B", 20) // As long as urgentNew: the ID decides.

	equal := []uuid.UUID{urgentNew, withTask}
	slices.SortFunc(equal, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	want := []uuid.UUID{urgentOld, withoutTask, equal[0], equal[1], high, normal, low}

	var order []uuid.UUID
	cursor := ""
	for range 10 {
		list := e.inbox("?limit=1" + cursor)
		if list.Total != len(want) {
			t.Errorf("total = %d, want %d", list.Total, len(want))
		}
		for _, it := range list.Items {
			order = append(order, it.Id)
			switch it.Id {
			case withoutTask:
				if it.Kind != gen.InboxKindSecret || it.Task != nil || it.ProjectName != nil || it.Secret == nil || it.Secret.Name != "A" ||
					it.Secret.Runner != "build-01" || it.Secret.Source != gen.SecretSourceVariable || it.Reason != gen.InboxReasonSecretCaught ||
					it.Audience != gen.AttentionAudiencePerson || !it.WaitingSince.Equal(base.Add(10*time.Minute)) || !it.Secret.CaughtAt.Equal(it.WaitingSince) {
					t.Errorf("secret without a task = %+v", it)
				}
			case withTask:
				if it.Kind != gen.InboxKindSecret || it.Task == nil || it.Task.Id != low || it.ProjectName == nil || *it.ProjectName != "shop" {
					t.Errorf("secret with a task = %+v", it)
				}
			default:
				if it.Kind != gen.InboxKindTask || it.Secret != nil || it.Task == nil || it.Task.Id != it.Id {
					t.Errorf("task item = %+v", it)
				}
			}
		}
		if list.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + *list.NextCursor
	}
	if !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}

	for audience, total := range map[string]int{"person": 7, "orchestrator": 0, "all": 7} {
		if list := e.inbox("?audience=" + audience); list.Total != total || len(list.Items) != total {
			t.Errorf("%s: total %d, items %d, want %d", audience, list.Total, len(list.Items), total)
		}
	}

	rec := doWith(e.withTokens(), readToken, http.MethodGet, "/inbox", nil)
	run := decode[gen.InboxList](t, rec, http.StatusOK)
	if run.Total != 5 || len(run.Items) != 5 || slices.ContainsFunc(run.Items, func(i gen.InboxItem) bool { return i.Kind != gen.InboxKindTask }) {
		t.Errorf("the token of a run sees %d: %+v", run.Total, run.Items)
	}
	mine := decode[gen.InboxList](t, doWith(e.withTokens(), personalToken, http.MethodGet, "/inbox", nil), http.StatusOK)
	if mine.Total != 7 {
		t.Errorf("a personal token sees %d, want 7", mine.Total)
	}

	// The item stays when the task is over.
	for _, state := range []string{"done", "canceled"} {
		e.exec(`UPDATE tasks SET state = $2, step_key = NULL, step_status = NULL WHERE id = $1`, low, state)
		if list := e.inbox(""); !slices.ContainsFunc(list.Items, func(i gen.InboxItem) bool { return i.Id == withTask }) {
			t.Errorf("the item of a %s task is gone", state)
		}
	}
	e.exec(`UPDATE runners SET deleted_at = now() WHERE id = $1`, runner)
	if list := e.inbox(""); !slices.ContainsFunc(list.Items, func(i gen.InboxItem) bool {
		return i.Id == withoutTask && i.Secret.Runner == "build-01"
	}) {
		t.Error("the item of a deleted runner is gone or lost the name")
	}
}

func TestInboxHoldsTasksProposalsAndCaughtSecrets(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	e := w.e
	token := e.orchestratorToken()
	w.settle()
	waiting := e.task(w.project.Id, "needs_attention", "research")
	other := e.task(w.project.Id, "needs_attention", "research")
	e.exec("UPDATE tasks SET attention_audience = 'orchestrator' WHERE id = $1", other)
	e.authority("tasks", "ask")
	create := map[string]any{"project_id": w.project.Id, "title": "new work", "state": "backlog"}
	if rec := e.asToken(token, http.MethodPost, "/tasks", "because", create); rec.Code != http.StatusAccepted {
		t.Fatalf("propose: %d %s", rec.Code, rec.Body.String())
	}
	secret := e.catch(e.runner("build-09"), nil, "runner_token", "")

	// The secret ranks as urgent, so it stands first.
	all := e.inbox("")
	if all.Total != 4 || len(all.Items) != 4 || all.Items[0].Id != secret {
		t.Fatalf("inbox = %+v", all)
	}
	kinds := map[gen.InboxItemKind]int{}
	var order, paged []uuid.UUID
	for _, it := range all.Items {
		kinds[it.Kind]++
		order = append(order, it.Id)
	}
	if kinds[gen.InboxKindTask] != 2 || kinds[gen.InboxKindProposal] != 1 || kinds[gen.InboxKindSecret] != 1 {
		t.Errorf("kinds = %v", kinds)
	}
	cursor := ""
	for range 5 {
		got := e.inbox("?limit=1" + cursor)
		if got.Total != 4 || len(got.Items) != 1 {
			t.Fatalf("page = %+v", got)
		}
		paged = append(paged, got.Items[0].Id)
		if got.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + *got.NextCursor
	}
	if !slices.Equal(paged, order) {
		t.Errorf("pages = %v, want %v", paged, order)
	}

	for audience, total := range map[string]int{"person": 3, "orchestrator": 1, "all": 4} {
		if got := e.inbox("?audience=" + audience); got.Total != total || len(got.Items) != total {
			t.Errorf("%s: total %d, items %d, want %d", audience, got.Total, len(got.Items), total)
		}
	}

	// The token of a run gets the tasks, no proposal and no secret.
	run := decode[gen.InboxList](t, doWith(e.withTokens(), readToken, http.MethodGet, "/inbox", nil), http.StatusOK)
	if run.Total != 2 || len(run.Items) != 2 || slices.ContainsFunc(run.Items, func(i gen.InboxItem) bool { return i.Kind != gen.InboxKindTask }) ||
		!slices.ContainsFunc(run.Items, func(i gen.InboxItem) bool { return i.Id == waiting }) {
		t.Errorf("the token of a run sees %d: %+v", run.Total, run.Items)
	}
}

func TestCloseACaughtSecret(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	runner := e.runner("build-01")
	task := e.started(project.Id)
	login := e.catch(runner, &task.Id, "github_login", "")
	match := e.catch(runner, nil, "pattern", "private key")
	before := e.getTask(task.Id)
	path := func(id uuid.UUID) string { return "/inbox/secrets/" + id.String() + "/close" }
	replaced := map[string]any{"resolution": "replaced"}
	notALogin := map[string]any{"resolution": "not_a_login"}

	tokens := e.withTokens()
	expectProblem(t, doWith(tokens, personalToken, http.MethodPost, path(login), replaced), http.StatusForbidden, gen.SessionRequired)
	// The token of a run only reads, so it is turned away before the route.
	expectProblem(t, doWith(tokens, readToken, http.MethodPost, path(login), replaced), http.StatusForbidden, gen.Forbidden)
	// Secrets stay with a person (decision 0009): the route is closed to the orchestrator.
	expectProblem(t, doWith(e.h, e.orchestratorToken(), http.MethodPost, path(login), replaced), http.StatusForbidden, gen.Forbidden)
	expectField(t, expectProblem(t, e.do(http.MethodPost, path(login), notALogin), http.StatusBadRequest, gen.ValidationFailed), "resolution", gen.OutOfRange)
	expectProblem(t, e.do(http.MethodPost, path(login), map[string]any{"resolution": "nope"}), http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPost, path(uuid.New()), replaced), http.StatusNotFound, gen.NotFound)

	sub := e.bus.Subscribe(t.Context())
	for id, body := range map[uuid.UUID]map[string]any{login: replaced, match: notALogin} {
		if rec := e.do(http.MethodPost, path(id), body); rec.Code != http.StatusNoContent {
			t.Fatalf("close = %d: %s", rec.Code, rec.Body.String())
		}
		ev := recv(t, sub, "inbox event")
		if ev.Kind != events.KindInbox || ev.ID != id || (id == login) != (ev.TaskID != nil && ev.ProjectID != nil) {
			t.Errorf("event = %+v", ev)
		}
		expectProblem(t, e.do(http.MethodPost, path(id), body), http.StatusConflict, gen.InvalidState)
	}
	var n int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM caught_secrets WHERE closed_at IS NOT NULL AND closed_by_user_id = $1`,
		e.user.ID).Scan(&n); err != nil || n != 2 {
		t.Errorf("closed by the user = %d, %v", n, err)
	}
	if list := e.inbox(""); list.Total != 0 || len(list.Items) != 0 {
		t.Errorf("inbox = %+v", list)
	}
	if after := e.getTask(task.Id); after.State != before.State || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("the task changed: %+v", after)
	}

	// Two at the same time: one closes, the other one is too late.
	again := e.catch(runner, nil, "runner_token", "")
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() { codes[i] = e.do(http.MethodPost, path(again), replaced).Code })
	}
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{http.StatusNoContent, http.StatusConflict}) {
		t.Errorf("codes = %v", codes)
	}
}
