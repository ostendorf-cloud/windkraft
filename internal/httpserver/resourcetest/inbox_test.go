// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func (e *env) inbox(query string) gen.InboxList {
	e.t.Helper()
	return decode[gen.InboxList](e.t, e.do(http.MethodGet, "/inbox"+query, nil), http.StatusOK)
}

// standsWith checks who acts next on a task and why it needs a person.
func (e *env) standsWith(task uuid.UUID, audience gen.AttentionAudience, reason gen.PersonReason) {
	e.t.Helper()
	got := e.getTask(task)
	var why gen.PersonReason
	if got.PersonReason != nil {
		why = *got.PersonReason
	}
	if got.AttentionAudience == nil || *got.AttentionAudience != audience || why != reason {
		e.t.Fatalf("task %d waits with %v (%q), want %s (%q)", got.Number, got.AttentionAudience, why, audience, reason)
	}
}

func (e *env) authority(key, mode string) {
	e.t.Helper()
	decode[gen.Orchestrator](e.t, e.do(http.MethodPatch, "/orchestrator", map[string]any{
		"authority": []map[string]any{{"key": key, "mode": mode}},
	}), http.StatusOK)
}

func (e *env) mode(mode string) {
	e.t.Helper()
	decode[gen.Orchestrator](e.t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"mode": mode}), http.StatusOK)
}

func TestItemsMoveToAPersonWhenTheOrchestratorMayNotKeepThem(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	e := w.e
	// The approval waits since before the orchestrator, so it is with the person.
	e.standsWith(w.task, gen.AttentionAudiencePerson, "")
	e.orchestratorToken()
	e.tick()
	// Switching it on moves nothing.
	e.standsWith(w.task, gen.AttentionAudiencePerson, "")

	fault := func(title string) uuid.UUID {
		t.Helper()
		task := e.newTask(w.project.Id, title)
		e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
		e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonRunFailed})
		e.standsWith(task.Id, gen.AttentionAudienceOrchestrator, "")
		return task.Id
	}
	first := fault("first")
	sent := e.count(`SELECT count(*) FROM notifications`)

	// Another key leaves the failure where it is.
	e.authority("plan", "ask")
	e.standsWith(first, gen.AttentionAudienceOrchestrator, "")
	e.authority("runs", "ask")
	e.standsWith(first, gen.AttentionAudiencePerson, gen.PersonReasonAuthority)
	if got, want := e.audiences(first), []string{"research orchestrator", "research person*"}; !slices.Equal(got, want) {
		t.Errorf("stays = %q, want %q", got, want)
	}
	// Back to alone, what went to the person stays there.
	e.authority("runs", "alone")
	e.tick()
	e.standsWith(first, gen.AttentionAudiencePerson, gen.PersonReasonAuthority)

	second := fault("second")
	sent++ // The new failure tells whoever opted in.
	e.mode("off")
	e.standsWith(second, gen.AttentionAudiencePerson, "")
	e.mode("external")
	e.standsWith(second, gen.AttentionAudiencePerson, "")
	if got := e.count(`SELECT count(*) FROM notifications`); got != sent {
		t.Errorf("notifications = %d, want %d: moving an item sends none", got, sent)
	}

	// An item that began to wait while the authority changed moves with the next tick.
	third := fault("third")
	e.exec("INSERT INTO orchestrator_authority (key, mode) VALUES ('runs', 'never')")
	e.standsWith(third, gen.AttentionAudienceOrchestrator, "")
	e.tick()
	e.standsWith(third, gen.AttentionAudiencePerson, gen.PersonReasonAuthority)
}

func TestInboxWithProposals(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	e := w.e
	token := e.orchestratorToken()
	w.settle()
	running := w.task
	e.exec("UPDATE tasks SET priority = 'low' WHERE id = $1", running)
	// A failure that waits for a person since before.
	waiting := e.task(w.project.Id, "needs_attention", "research")
	e.authority("tasks", "ask")

	propose := func(method, path string, body any) {
		t.Helper()
		if rec := e.asToken(token, method, path, "because", body); rec.Code != http.StatusAccepted {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
		}
	}
	create := map[string]any{"project_id": w.project.Id, "title": "new work", "state": "backlog"}
	propose(http.MethodPost, "/tasks", create)
	propose(http.MethodPatch, "/tasks/"+running.String(), map[string]any{"priority": "urgent"})
	propose(http.MethodPost, "/tasks/"+waiting.String()+"/comments", map[string]any{"body": "Look."})
	// The same open proposal again adds nothing.
	propose(http.MethodPost, "/tasks", create)

	// One row for each subject, the normal priority first.
	list := e.inbox("")
	if list.Total != 3 || len(list.Items) != 3 {
		t.Fatalf("inbox = %+v", list)
	}
	row, fresh, onRunning := list.Items[0], list.Items[1], list.Items[2]
	if row.Kind != gen.InboxKindTask || row.Id != waiting || row.OpenProposals != 1 || row.Proposal != nil {
		t.Errorf("row of the waiting task = %+v", row)
	}
	if fresh.Kind != gen.InboxKindProposal || fresh.Task != nil || fresh.ProjectName != nil || fresh.Proposal == nil ||
		fresh.Reason != gen.InboxReasonProposal || fresh.Audience != gen.AttentionAudiencePerson || fresh.Id != fresh.Proposal.Id {
		t.Errorf("proposal without a task = %+v", fresh)
	}
	if onRunning.Kind != gen.InboxKindProposal || onRunning.Task == nil || onRunning.Task.Id != running || onRunning.ProjectName == nil {
		t.Errorf("proposal on a running task = %+v", onRunning)
	}

	// Paging goes through tasks and proposals in the same order.
	var order []uuid.UUID
	cursor := ""
	for page := range 4 {
		got := e.inbox("?limit=1" + cursor)
		if got.Total != 3 || len(got.Items) != 1 {
			t.Fatalf("page %d = %+v", page, got)
		}
		order = append(order, got.Items[0].Id)
		if got.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + *got.NextCursor
	}
	if !slices.Equal(order, []uuid.UUID{row.Id, fresh.Id, onRunning.Id}) {
		t.Errorf("order = %v", order)
	}
	if got := e.inbox("?audience=person"); got.Total != 3 {
		t.Errorf("of a person = %+v", got)
	}
	if got := e.inbox("?audience=orchestrator"); got.Total != 0 || len(got.Items) != 0 {
		t.Errorf("of the orchestrator = %+v", got)
	}

	// The token of a run reads no log, so no proposal.
	ofRun := decode[gen.InboxList](t, doWith(e.withTokens(), readToken, http.MethodGet, "/inbox", nil), http.StatusOK)
	if ofRun.Total != 1 || len(ofRun.Items) != 1 || ofRun.Items[0].Id != waiting || ofRun.Items[0].OpenProposals != 0 {
		t.Errorf("inbox of a run = %+v", ofRun)
	}

	// One message for each proposal with a row of its own.
	if got := e.count(`SELECT count(*) FROM notifications WHERE reason = 'proposal' AND audience = 'person'`); got != 2 {
		t.Errorf("notifications of proposals = %d, want 2", got)
	}
	if got := e.count(`SELECT count(*) FROM notifications WHERE reason = 'proposal' AND task_id IS NULL`); got != 1 {
		t.Errorf("notifications without a task = %d, want 1", got)
	}

	// A push that still waits for its turn is dropped once nothing is left to decide.
	e.exec("INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, locale) VALUES ($1, 'https://push.example.com/1', 'k', 'a', 'en')", e.user.ID)
	e.exec(`INSERT INTO notification_deliveries (notification_id, user_id, channel, push_subscription_id, next_attempt_at)
		SELECT n.id, $1, 'push', s.id, now() + interval '1 hour' FROM notifications n, push_subscriptions s WHERE n.reason = 'proposal'`, e.user.ID)
	// The worker of the notifier can run at any moment. This pass must leave the pushes alone.
	if err := e.notifier.Release(t.Context()); err != nil {
		t.Fatalf("Release: %v", err)
	}
	skipped := func() int {
		t.Helper()
		err := sqlcgen.New(e.pool).SkipDeliveries(t.Context(), sqlcgen.SkipDeliveriesParams{UserID: e.user.ID, At: time.Now().Add(2 * time.Hour)})
		if err != nil {
			t.Fatalf("SkipDeliveries: %v", err)
		}
		return e.count(`SELECT count(*) FROM notification_deliveries WHERE status = 'skipped'`)
	}
	if got := skipped(); got != 0 {
		t.Errorf("skipped with open proposals = %d", got)
	}

	decode[gen.OrchestratorLogEntry](t, e.decide(fresh.Id, "accept", nil), http.StatusOK)
	decode[gen.OrchestratorLogEntry](t, e.decide(onRunning.Id, "decline", nil), http.StatusOK)
	if got := e.inbox(""); got.Total != 1 || got.Items[0].Id != waiting {
		t.Errorf("after the decisions = %+v", got)
	}
	if got := skipped(); got != 2 {
		t.Errorf("skipped after the decisions = %d, want 2", got)
	}
}

// Without an orchestrator a failure and a runner that is not ready need a
// person, who hears of them without the opt-in. With one they do not.
func TestNotificationsFollowTheMode(t *testing.T) {
	t.Parallel()
	for mode, want := range map[string]string{"off": "person", "external": "orchestrator"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv(t)
			w := e.workflow("flow", "build")
			project := e.project("shop", w.Id)
			if mode != "off" {
				e.mode(mode)
			}
			task := e.newTask(project.Id, "x")
			e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
			e.apply(task.Id, engine.Command{Kind: engine.CmdAttention, Reason: engine.ReasonRunFailed})
			if got := e.count(`SELECT count(*) FROM notifications WHERE audience = $1`, want); got != 1 {
				t.Errorf("notifications for %s = %d, want 1", want, got)
			}

			runner := e.runnerOf("broken", "a", 1, true)
			e.started(project.Id)
			e.tickOnly()
			e.refuseHost(runner, e.hub.lastStart(t).RunID)
			if got := e.count(`SELECT count(*) FROM notifications WHERE kind = 'runner_not_ready' AND audience = $1`, want); got != 1 {
				t.Errorf("notifications about the runner for %s = %d, want 1", want, got)
			}
			if got := e.count(`SELECT count(*) FROM runners WHERE id = $1 AND not_ready_audience = $2`, runner, want); got != 1 {
				t.Errorf("the runner does not wait for %s", want)
			}
		})
	}
}

// The orchestrator and a person answer the same request: the first one wins and
// the second is refused, as before.
func TestTheSecondAnswerIsRefused(t *testing.T) {
	t.Parallel()
	w := toPlanApproval(t)
	token := w.e.orchestratorToken()
	request := w.e.getTask(w.task).PendingRequest.Id
	decode[gen.Task](t, w.orchestratorRespond(token, map[string]any{"outcome": "approve"}), http.StatusOK)
	rec := w.e.do(http.MethodPost, "/tasks/"+w.task.String()+"/respond", map[string]any{"request_id": request, "outcome": "approve"})
	expectProblem(t, rec, http.StatusConflict, gen.InvalidState)
}

func TestTheOldNamesAreGone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, path := range []string{"/tasks/" + uuid.NewString() + "/escalate", "/inbox?audience=owner", "/inbox?audience=operator"} {
		method, want := http.MethodGet, http.StatusBadRequest
		if path[1] == 't' {
			method, want = http.MethodPost, http.StatusNotFound
		}
		if rec := e.do(method, path, nil); rec.Code != want {
			t.Errorf("%s %s = %s, want %d", method, path, strconv.Itoa(rec.Code), want)
		}
	}
}

type declineFirstProposal struct {
	e        *env
	decline  func(uuid.UUID)
	declined atomic.Bool
}

func (p *declineFirstProposal) Proposals(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (map[uuid.UUID]gen.OrchestratorLogEntry, error) {
	if len(ids) > 0 && p.declined.CompareAndSwap(false, true) {
		p.decline(ids[0])
	}
	return p.e.api.Orchestrator().Proposals(ctx, q, ids)
}

func TestListInboxAfterEmptyPage(t *testing.T) {
	t.Parallel()
	w := newWalker(t, false)
	e := w.e
	token := e.orchestratorToken()
	w.settle()
	e.authority("tasks", "ask")
	for _, title := range []string{"first", "second"} {
		rec := e.asToken(token, http.MethodPost, "/tasks", "because", map[string]any{"project_id": w.project.Id, "title": title, "state": "backlog"})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("proposal: %d %s", rec.Code, rec.Body.String())
		}
	}
	before := e.inbox("?audience=person")
	if len(before.Items) != 2 || before.Items[0].Kind != gen.InboxKindProposal || before.Items[1].Kind != gen.InboxKindProposal {
		t.Fatalf("proposals = %+v", before)
	}
	// The person acts in a separate session. The inbox context carries the CLI token.
	e.api.SetProposals(&declineFirstProposal{e: e.env, decline: func(id uuid.UUID) {
		if rec := e.decide(id, "decline", nil); rec.Code != http.StatusOK {
			t.Errorf("decline: %d %s", rec.Code, rec.Body.String())
		}
	}})
	h := e.withTokens()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if n > 2 {
			t.Errorf("unexpected page %d", n)
			rw.WriteHeader(http.StatusBadRequest)
			return
		}
		r.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		var page gen.InboxList
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK {
			t.Errorf("page %d: %d %v", n, rec.Code, err)
		}
		if n == 1 && (len(page.Items) != 0 || page.NextCursor == nil || *page.NextCursor == "") {
			t.Errorf("first page = %+v", page)
		}
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(rec.Code)
		_, _ = rw.Write(rec.Body.Bytes())
	}))
	t.Cleanup(srv.Close)
	c := cli.NewClient(cli.Config{Server: srv.URL, Token: cli.Secret(personalToken)}, "test")
	got, err := c.ListInbox(t.Context(), 1, "person")
	if err != nil || len(got) != 1 || got[0].Id != before.Items[1].Id {
		t.Fatalf("inbox = %+v, %v", got, err)
	}
}
