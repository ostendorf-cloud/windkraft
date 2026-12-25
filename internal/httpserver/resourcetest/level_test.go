// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// levels is an installation whose orchestrator acts from outside.
type levels struct {
	*env
	token   string
	project gen.Project
}

func newLevels(t *testing.T) *levels {
	t.Helper()
	e := newEnv(t)
	w := e.workflow("levels", "research", "build")
	return &levels{env: e, project: e.project("shop", w.Id), token: e.orchestratorToken()}
}

// item is a task with a fault that waits for the audience.
func (l *levels) item(audience string) uuid.UUID {
	l.t.Helper()
	id := l.open()
	l.exec(`UPDATE tasks SET state = 'needs_attention', step_key = 'research', step_status = NULL, attention_reason = 'run_failed',
		attention_audience = $2, attention_level = 'normal' WHERE id = $1`, id, audience)
	return id
}

// open is a task without an item.
func (l *levels) open() uuid.UUID {
	l.t.Helper()
	return l.task(l.project.Id, "backlog", "research")
}

// blocks lets a new task in a state wait for the other one.
func (l *levels) blocks(blocker uuid.UUID, state string) uuid.UUID {
	l.t.Helper()
	id := l.open()
	l.exec(`UPDATE tasks SET state = $2 WHERE id = $1`, id, state)
	l.exec(`INSERT INTO task_dependencies (task_id, blocked_by_id, created_by) VALUES ($1, $2, 'user')`, id, blocker)
	return id
}

func (l *levels) set(task uuid.UUID, level string) *httptest.ResponseRecorder {
	l.t.Helper()
	return l.asToken(l.token, http.MethodPut, "/tasks/"+task.String()+"/level", "Work stands still.", map[string]any{"level": level})
}

func (l *levels) passOn(task uuid.UUID, level string) *httptest.ResponseRecorder {
	l.t.Helper()
	return l.asToken(l.token, http.MethodPost, "/tasks/"+task.String()+"/pass-on", "Decide.", map[string]any{"reason": "Decide.", "level": level})
}

// refused checks a refused level and that the answer says why.
func (l *levels) refused(rec *httptest.ResponseRecorder, why string) {
	l.t.Helper()
	p := expectProblem(l.t, rec, http.StatusConflict, gen.InvalidState)
	if !strings.Contains(deref(p.Detail), why) {
		l.t.Errorf("detail = %q, want %q in it", deref(p.Detail), why)
	}
}

func (l *levels) allowed(rec *httptest.ResponseRecorder) {
	l.t.Helper()
	got := decode[gen.Task](l.t, rec, http.StatusOK)
	if got.AttentionLevel == nil || *got.AttentionLevel != gen.NotificationLevelUrgent {
		l.t.Errorf("attention_level = %v, want urgent", got.AttentionLevel)
	}
}

func TestUrgentNeedsThreeTasksThatWait(t *testing.T) {
	t.Parallel()
	l := newLevels(t)
	item := l.item("person")
	direct := l.blocks(item, "backlog")
	// Neither a finished task nor a waived link counts, and both end their branch.
	l.blocks(l.blocks(item, "done"), "backlog")
	l.blocks(item, "canceled")
	waived := l.blocks(item, "backlog")
	l.exec(`UPDATE task_dependencies SET waived_at = now() WHERE task_id = $1`, waived)
	l.blocks(item, "backlog")
	before := len(l.notifications())
	l.refused(l.set(item, "urgent"), "2 open tasks wait")
	if n := len(l.notifications()); n != before {
		t.Errorf("a refusal stored a notification")
	}
	if len(l.entries("")) != 0 {
		t.Errorf("a refusal is in the log: %+v", l.entries(""))
	}
	l.blocks(direct, "backlog") // the third one, indirectly
	l.allowed(l.set(item, "urgent"))
}

func TestUrgentWithATargetRelease(t *testing.T) {
	t.Parallel()
	l := newLevels(t)
	release := func(id uuid.UUID) { l.exec(`UPDATE tasks SET target_release = 'next' WHERE id = $1`, id) }

	own := l.item("person")
	release(own)
	l.allowed(l.set(own, "urgent"))

	direct := l.item("person")
	release(l.blocks(direct, "backlog"))
	l.allowed(l.set(direct, "urgent"))

	indirect := l.item("person")
	release(l.blocks(l.blocks(indirect, "backlog"), "backlog"))
	l.allowed(l.set(indirect, "urgent"))

	canceled := l.item("person")
	release(l.blocks(canceled, "canceled"))
	l.refused(l.set(canceled, "urgent"), "target release")
}

func TestUrgentForACaughtSecret(t *testing.T) {
	t.Parallel()
	l := newLevels(t)
	item := l.item("person")
	l.refused(l.set(item, "urgent"), "no open caught secret")
	secret := l.catch(l.runner("build-01"), &item, "variable", "DB_PASSWORD")
	l.allowed(l.set(item, "urgent"))
	items := l.inbox("?audience=person").Items
	i := slices.IndexFunc(items, func(it gen.InboxItem) bool { return it.Id == secret })
	if i < 0 {
		t.Fatalf("the secret is not in the inbox: %+v", items)
	}
	if items[i].Level != gen.NotificationLevelUrgent {
		t.Errorf("level of the secret = %q, want urgent", items[i].Level)
	}
	// A secret that a person closed allows nothing anymore.
	decode[gen.Task](t, l.set(item, "important"), http.StatusOK)
	if rec := l.do(http.MethodPost, "/inbox/secrets/"+secret.String()+"/close", map[string]any{"resolution": "replaced"}); rec.Code != http.StatusNoContent {
		t.Fatalf("close = %d: %s", rec.Code, rec.Body)
	}
	l.refused(l.set(item, "urgent"), "no open caught secret")
}

func TestOnlyThreeAreUrgentInADay(t *testing.T) {
	t.Parallel()
	l := newLevels(t)
	ready := func() uuid.UUID {
		id := l.item("person")
		l.exec(`UPDATE tasks SET target_release = 'next' WHERE id = $1`, id)
		return id
	}
	// None of these is expanded, and they count all the same.
	first := ready()
	l.allowed(l.set(first, "urgent"))
	l.allowed(l.set(ready(), "urgent"))

	// Two ask for the last place at once: one gets it.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range codes {
		id := ready()
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = l.set(id, "urgent").Code
		}()
	}
	wg.Wait()
	if codes[0]+codes[1] != http.StatusOK+http.StatusConflict {
		t.Fatalf("codes = %v, want one 200 and one 409", codes)
	}
	// The same level again is answered before the rules.
	l.allowed(l.set(first, "urgent"))
	// A lower level frees no place.
	decode[gen.Task](t, l.set(first, "important"), http.StatusOK)
	fourth := ready()
	l.refused(l.set(fourth, "urgent"), "last 24 hours")
	l.exec(`UPDATE notifications SET created_at = created_at - interval '25 hours', expanded_at = now() - interval '25 hours'`)
	l.allowed(l.set(fourth, "urgent"))
}

func TestARefusedLevelDoesNotPassAnItemOn(t *testing.T) {
	t.Parallel()
	l := newLevels(t)
	item := l.item("orchestrator")
	l.refused(l.set(item, "important"), "waits for a person")
	l.refused(l.set(l.open(), "important"), "waits for a person")
	l.refused(l.passOn(item, "urgent"), "urgent is not allowed")
	got := l.getTask(item)
	if got.AttentionAudience == nil || *got.AttentionAudience != gen.AttentionAudienceOrchestrator || len(l.entries("")) != 0 {
		t.Errorf("task = %+v, entries = %d", got, len(l.entries("")))
	}
	passed := decode[gen.Task](t, l.passOn(item, "important"), http.StatusOK)
	if passed.AttentionLevel == nil || *passed.AttentionLevel != gen.NotificationLevelImportant {
		t.Errorf("attention_level = %v", passed.AttentionLevel)
	}
	list := decode[gen.InboxList](t, l.do(http.MethodGet, "/inbox?audience=person", nil), http.StatusOK)
	if len(list.Items) != 1 || list.Items[0].Level != gen.NotificationLevelImportant {
		t.Errorf("inbox = %+v", list.Items)
	}
}

func TestOnlyTheOrchestratorSetsALevel(t *testing.T) {
	t.Parallel()
	l := newLevels(t)
	mine, its := l.item("person"), l.item("orchestrator")
	for name, send := range map[string]func(method, path string, body any) *httptest.ResponseRecorder{
		"a session": l.do, "a personal token": l.withToken,
	} {
		t.Log(name)
		expectProblem(t, send(http.MethodPut, "/tasks/"+mine.String()+"/level", map[string]any{"level": "important"}), http.StatusForbidden, gen.Forbidden)
		expectProblem(t, send(http.MethodPost, "/tasks/"+its.String()+"/pass-on", map[string]any{"reason": "Decide.", "level": "normal"}), http.StatusForbidden, gen.Forbidden)
	}
	got := l.getTask(its)
	if got.AttentionAudience == nil || *got.AttentionAudience != gen.AttentionAudienceOrchestrator {
		t.Errorf("the item was passed on: %+v", got)
	}
}

func TestTheLogHoldsTheLevelFromBeforeAndAfter(t *testing.T) {
	t.Parallel()
	l := newLevels(t)
	item := l.item("person")
	decode[gen.Task](t, l.set(item, "important"), http.StatusOK)
	entry := l.newest()
	if entry.Operation != "setTaskLevel" || entry.Key != gen.KeyPassOn || entry.Reason != "Work stands still." || entry.TakeBack.Possible {
		t.Fatalf("entry = %+v", entry)
	}
	before, result := (*entry.Before)["level"], (*entry.Result)["level"]
	if before != "normal" || result != "important" {
		t.Errorf("levels in the log = %v to %v", before, result)
	}
}

// An item the orchestrator may not keep is important, without a notification.
func TestAnItemMovedToAPersonIsImportant(t *testing.T) {
	t.Parallel()
	l := newLevels(t)
	item := l.item("orchestrator")
	before := len(l.notifications())
	decode[gen.Orchestrator](t, l.do(http.MethodPatch, "/orchestrator", map[string]any{"mode": "off"}), http.StatusOK)
	got := l.getTask(item)
	if got.AttentionLevel == nil || *got.AttentionLevel != gen.NotificationLevelImportant || len(l.notifications()) != before {
		t.Errorf("attention_level = %v, notifications %d", got.AttentionLevel, len(l.notifications())-before)
	}
}

// level checks how urgent the item of a task is.
func (e *env) level(task uuid.UUID, want gen.NotificationLevel) {
	e.t.Helper()
	switch got := e.getTask(task).AttentionLevel; {
	case got == nil:
		e.t.Errorf("attention_level = null, want %s", want)
	case *got != want:
		e.t.Errorf("attention_level = %s, want %s", *got, want)
	}
}

// needsPerson counts the notifications of the item of a task, those of one
// level or all of them for an empty level.
func (e *env) needsPerson(task uuid.UUID, level string) int {
	e.t.Helper()
	return e.count("SELECT count(*) FROM notifications WHERE kind = 'needs_person' AND task_id = $1 AND ($2 = '' OR level = $2)", task, level)
}

func TestAnItemHandedOverAfterTheMinutesIsImportant(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	task := e.failedTask()
	e.level(task, gen.NotificationLevelNormal)
	before, important := e.needsPerson(task, ""), e.needsPerson(task, "important")

	e.pass(61 * time.Minute)
	e.stands(task, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
	e.level(task, gen.NotificationLevelImportant)
	if all, loud := e.needsPerson(task, "")-before, e.needsPerson(task, "important")-important; all != 1 || loud != 1 {
		t.Errorf("new notifications = %d, important ones = %d, want one important one", all, loud)
	}
}

func TestItemsOfAnOrchestratorThatDoesNotReactAreImportant(t *testing.T) {
	t.Parallel()
	e := newSilentEnv(t)
	moved := e.failedTask()
	e.level(moved, gen.NotificationLevelNormal)
	before := e.needsPerson(moved, "")

	e.silence(31 * time.Minute)
	e.stands(moved, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
	e.level(moved, gen.NotificationLevelImportant)
	if n := e.needsPerson(moved, "") - before; n != 0 {
		t.Errorf("notifications of its own = %d, want none", n)
	}
	if n := e.count("SELECT count(*) FROM notifications WHERE reason = 'orchestrator_not_reacting' AND level = 'important'"); n != 1 {
		t.Errorf("important notifications about the orchestrator = %d, want 1", n)
	}

	// An item that starts now goes to a person with the same level.
	started := e.failedTask()
	e.stands(started, gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
	e.level(started, gen.NotificationLevelImportant)
	if n := e.needsPerson(started, "important"); n != 1 {
		t.Errorf("important notifications of the new item = %d, want 1", n)
	}
}
