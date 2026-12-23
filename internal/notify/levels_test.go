// SPDX-License-Identifier: Elastic-2.0

package notify_test

import (
	"encoding/json"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
)

// levelWorld is a world with a push channel and a webhook channel that record
// what they send.
type levelWorld struct {
	*world
	push, hook *fake
	service    *notify.Service
	tasks      int
}

func newLevelWorld(t *testing.T) *levelWorld {
	t.Helper()
	w := &levelWorld{world: newWorld(t), push: &fake{results: []notify.Result{{OK: true}}}, hook: &fake{results: []notify.Result{{OK: true}}}}
	w.service = w.newService(w.push)
	return w
}

func (w *levelWorld) newService(push *fake) *notify.Service {
	return notify.New(notify.Options{
		Pool: w.pool, Channels: map[string]notify.Channel{notify.ChannelPush: push, notify.ChannelWebhook: w.hook},
		Logger: slog.New(slog.DiscardHandler), Now: w.clock.now,
	})
}

// person is a user with one push subscription.
func (w *levelWorld) person() uuid.UUID {
	w.t.Helper()
	user := w.user()
	w.subscription(user, "https://push.example.com/"+user.String())
	return user
}

// waiting is a new task that waits for a person.
func (w *levelWorld) waiting() uuid.UUID {
	w.t.Helper()
	w.tasks++
	id := w.insert(`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'Waiting', 'new', 'agent') RETURNING id`, w.project)
	w.open(id)
	return id
}

func (w *levelWorld) open(task uuid.UUID) {
	w.exec(`UPDATE tasks SET state = 'needs_attention', attention_reason = 'run_failed' WHERE id = $1`, task)
}

func (w *levelWorld) answer(task uuid.UUID) {
	w.exec(`UPDATE tasks SET state = 'new', attention_reason = NULL WHERE id = $1`, task)
}

// item stores that the task needs a person, the way the engine does.
func (w *levelWorld) item(task uuid.UUID, level engine.Level, title string) {
	w.t.Helper()
	w.store(engine.Notification{
		Kind: engine.NotifyNeedsPerson, Reason: engine.ReasonNeedsAttention, Level: level, Audience: "person",
		TaskID: task, ProjectID: w.project, TaskNumber: 7, Title: title, OccurredAt: w.clock.now(),
	})
}

func (w *levelWorld) caughtSecret() {
	w.t.Helper()
	w.store(engine.Notification{
		Kind: engine.NotifyNeedsPerson, Reason: engine.ReasonSecretCaught, Level: engine.LevelUrgent, Audience: "person",
		Secret: &engine.CaughtSecret{Source: "pattern", Name: "npm token", Runner: "build-01"}, OccurredAt: w.clock.now(),
	})
}

func (w *levelWorld) store(n engine.Notification) {
	w.t.Helper()
	if err := w.service.Notify(w.t.Context(), sqlcgen.New(w.pool), n); err != nil {
		w.t.Fatalf("Notify: %v", err)
	}
}

// pass is what one pass of the worker does.
func (w *levelWorld) pass(s *notify.Service) {
	w.t.Helper()
	if err := s.Expand(w.t.Context()); err != nil {
		w.t.Fatalf("Expand: %v", err)
	}
	if err := s.Release(w.t.Context()); err != nil {
		w.t.Fatalf("Release: %v", err)
	}
	if _, err := s.SendDue(w.t.Context()); err != nil {
		w.t.Fatalf("SendDue: %v", err)
	}
}

// after moves the clock and runs a pass, and returns the pushes of that pass.
func (w *levelWorld) after(d time.Duration) []notify.Message {
	w.t.Helper()
	w.clock.advance(d)
	before := w.push.count()
	w.pass(w.service)
	w.push.mu.Lock()
	defer w.push.mu.Unlock()
	return slices.Clone(w.push.notes[before:])
}

func (w *levelWorld) status(sql string) int {
	w.t.Helper()
	return w.count(`SELECT count(*) FROM notification_deliveries WHERE channel = 'push' AND ` + sql)
}

func TestAnImportantItemIsPushedAfterTwoMinutes(t *testing.T) {
	t.Parallel()
	w := newLevelWorld(t)
	w.person()
	w.item(w.waiting(), engine.LevelImportant, "A")
	if got := w.after(0); len(got) != 0 {
		t.Fatalf("pushes at once = %d", len(got))
	}
	if got := w.after(2*time.Minute - time.Second); len(got) != 0 {
		t.Fatalf("pushes at 1:59 = %d", len(got))
	}
	if got := w.after(time.Second); len(got) != 1 || got[0].Count != 1 || got[0].Level != engine.LevelImportant {
		t.Fatalf("pushes at 2:00 = %+v", got)
	}
}

func TestANormalItemIsNotPushed(t *testing.T) {
	t.Parallel()
	w := newLevelWorld(t)
	user := w.person()
	w.webhook(user, true)
	w.item(w.waiting(), engine.LevelNormal, "A")
	if got := w.after(time.Hour); len(got) != 0 || w.status("true") != 0 || w.hook.count() != 1 {
		t.Errorf("pushes = %d, push deliveries = %d, webhooks = %d", len(got), w.status("true"), w.hook.count())
	}
}

func TestAnItemAnsweredInTimeIsNotPushed(t *testing.T) {
	t.Parallel()
	w := newLevelWorld(t)
	user := w.person()
	w.webhook(user, true)
	task := w.waiting()
	w.item(task, engine.LevelImportant, "A")
	w.after(0)
	if w.hook.count() != 1 {
		t.Fatalf("webhooks at once = %d", w.hook.count())
	}
	w.answer(task)
	if got := w.after(2 * time.Minute); len(got) != 0 || w.status("status = 'skipped'") != 1 {
		t.Errorf("pushes = %d, skipped = %d", len(got), w.status("status = 'skipped'"))
	}
}

func TestAnItemThatWaitsAgainPushesTheNewerNotificationOnly(t *testing.T) {
	t.Parallel()
	w := newLevelWorld(t)
	w.person()
	task := w.waiting()
	w.item(task, engine.LevelImportant, "first")
	w.after(0)
	w.answer(task)
	w.clock.advance(time.Minute)
	w.open(task)
	w.item(task, engine.LevelImportant, "second")
	// The first is due, the second is not.
	if got := w.after(time.Minute); len(got) != 0 {
		t.Fatalf("pushes = %+v", got)
	}
	if got := w.after(time.Minute); len(got) != 1 || got[0].Title != "second" || got[0].Count != 1 {
		t.Fatalf("pushes = %+v", got)
	}
	if n := w.status("status = 'skipped'"); n != 1 {
		t.Errorf("skipped = %d", n)
	}
}

func TestPushesWithinFiveMinutesAreOne(t *testing.T) {
	t.Parallel()
	w := newLevelWorld(t)
	w.person()
	w.item(w.waiting(), engine.LevelImportant, "A")
	w.after(0)
	if got := w.after(2 * time.Minute); len(got) != 1 {
		t.Fatalf("first push = %d", len(got))
	}
	for _, title := range []string{"B", "C", "D"} {
		w.item(w.waiting(), engine.LevelImportant, title)
		w.after(30 * time.Second)
	}
	// 4:59 after the push.
	if got := w.after(3*time.Minute + 29*time.Second); len(got) != 0 {
		t.Fatalf("pushes within 5 minutes = %+v", got)
	}
	got := w.after(time.Second)
	if len(got) != 1 || got[0].Count != 3 || got[0].Title != "D" {
		t.Fatalf("grouped push = %+v", got)
	}
	if n := w.status("status = 'merged' AND merged_into IS NOT NULL"); n != 2 {
		t.Errorf("merged = %d", n)
	}
}

func TestEachDeviceGetsOnePush(t *testing.T) {
	t.Parallel()
	w := newLevelWorld(t)
	user := w.person()
	w.subscription(user, "https://push.example.com/second")
	w.item(w.waiting(), engine.LevelImportant, "A")
	w.item(w.waiting(), engine.LevelImportant, "B")
	w.after(0)
	got := w.after(2 * time.Minute)
	if len(got) != 2 || got[0].Count != 2 || got[1].Count != 2 {
		t.Fatalf("pushes = %+v", got)
	}
}

func TestQuietHoursAndAnAbsenceHoldBackAllButUrgent(t *testing.T) {
	t.Parallel()
	// The clock starts at 12:00 UTC.
	for name, setting := range map[string]string{
		"quiet hours": `UPDATE users SET quiet_from = 660, quiet_to = 780, quiet_time_zone = 'UTC', notify_orchestrator = true`,
		"away":        `UPDATE users SET away_until = '2026-12-21 13:00:00+00', notify_orchestrator = true`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newLevelWorld(t)
			w.person()
			w.exec(setting)
			answered := w.waiting()
			w.item(answered, engine.LevelImportant, "answered")
			w.item(w.waiting(), engine.LevelImportant, "open")
			w.store(engine.Notification{Kind: engine.NotifyDone, TaskID: w.task, ProjectID: w.project, TaskNumber: 1, Title: "done", OccurredAt: w.clock.now()})
			runner := w.insert(`INSERT INTO runners (id, name, token_hash) VALUES (uuidv7(), 'box', sha256('box')) RETURNING id`)
			w.store(engine.Notification{Kind: engine.NotifyRunnerNotReady, Reason: "login", Audience: "orchestrator", RunnerID: runner, Title: "box", OccurredAt: w.clock.now()})
			w.item(w.waiting(), engine.LevelUrgent, "urgent")

			if got := w.after(0); len(got) != 1 || got[0].Title != "urgent" {
				t.Fatalf("pushes at once = %+v", got)
			}
			w.answer(answered)
			if got := w.after(time.Hour - time.Second); len(got) != 0 {
				t.Fatalf("pushes while held = %+v", got)
			}
			// 13:00 is the end of both.
			if got := w.after(time.Second); len(got) != 1 || got[0].Count != 3 {
				t.Fatalf("pushes at the end = %+v", got)
			}
			if n := w.status("status = 'skipped'"); n != 1 {
				t.Errorf("skipped = %d", n)
			}
		})
	}
}

func (w *levelWorld) levels(level engine.Level) int {
	w.t.Helper()
	return w.count(`SELECT count(*) FROM notifications WHERE level = '` + string(level) + `'`)
}

func TestAtMostThreeAreUrgentInADay(t *testing.T) {
	t.Parallel()
	w := newLevelWorld(t)
	w.person()
	for range 4 {
		w.item(w.waiting(), engine.LevelUrgent, "A")
		w.after(time.Second)
	}
	if urgent, important := w.levels(engine.LevelUrgent), w.levels(engine.LevelImportant); urgent != 3 || important != 1 {
		t.Fatalf("urgent = %d, important = %d", urgent, important)
	}
	w.clock.advance(24 * time.Hour)
	w.item(w.waiting(), engine.LevelUrgent, "B")
	w.after(0)
	if n := w.levels(engine.LevelUrgent); n != 4 {
		t.Errorf("urgent after a day = %d, want 4", n)
	}
}

func TestTwoServersKeepTheUrgentLimit(t *testing.T) {
	t.Parallel()
	w := newLevelWorld(t)
	w.person()
	// More than two batches of 100, so that both servers expand some.
	for range 250 {
		w.item(w.task, engine.LevelUrgent, "A")
	}
	var wg sync.WaitGroup
	for _, s := range []*notify.Service{w.service, w.newService(w.push)} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Expand(t.Context()); err != nil {
				t.Errorf("Expand: %v", err)
			}
		}()
	}
	wg.Wait()
	if n := w.levels(engine.LevelUrgent); n != 3 {
		t.Errorf("urgent = %d, want 3", n)
	}
}

func TestAFailedGroupedPushSendsWhatIsStillOpen(t *testing.T) {
	t.Parallel()
	w := newLevelWorld(t)
	w.push.results = []notify.Result{{Retry: true, Detail: "status 503"}, {OK: true}}
	w.person()
	first, second := w.waiting(), w.waiting()
	w.item(first, engine.LevelImportant, "first")
	w.item(second, engine.LevelImportant, "second")
	w.item(w.waiting(), engine.LevelImportant, "third")
	w.after(0)
	if got := w.after(2 * time.Minute); len(got) != 1 || got[0].Count != 3 {
		t.Fatalf("first try = %+v", got)
	}
	if n := w.status("status = 'pending' AND released_at IS NULL AND merged_into IS NULL AND attempts = 1"); n != 3 {
		t.Fatalf("waiting again = %d, want 3", n)
	}
	w.answer(second)
	got := w.after(notify.DefaultBackoff[0])
	if len(got) != 1 || got[0].Count != 2 {
		t.Fatalf("second try = %+v", got)
	}
}

func TestACaughtSecretOverTheLimitKeepsAPushOfItsOwn(t *testing.T) {
	t.Parallel()
	w := newLevelWorld(t)
	w.person()
	for range 3 {
		w.item(w.waiting(), engine.LevelUrgent, "urgent")
	}
	w.after(0)
	w.item(w.waiting(), engine.LevelImportant, "A")
	w.item(w.waiting(), engine.LevelImportant, "B")
	w.caughtSecret()
	w.caughtSecret()
	w.after(0)
	got := w.after(2 * time.Minute)
	var secrets, grouped int
	for _, m := range got {
		switch {
		case m.Reason == engine.ReasonSecretCaught && m.Count == 1 && m.Level == engine.LevelImportant && m.Secret != nil:
			secrets++
		case m.Count == 2:
			grouped++
		}
	}
	if secrets != 2 || grouped != 1 || len(got) != 3 {
		body, _ := json.Marshal(got)
		t.Errorf("pushes = %s", body)
	}
}

func TestTwoServersReleaseEachDeliveryOnce(t *testing.T) {
	t.Parallel()
	w := newLevelWorld(t)
	for range 10 {
		w.person()
	}
	w.item(w.waiting(), engine.LevelImportant, "A")
	w.item(w.waiting(), engine.LevelImportant, "B")
	if err := w.service.Expand(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.clock.advance(2 * time.Minute)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := w.newService(w.push).Release(t.Context()); err != nil {
				t.Errorf("Release: %v", err)
			}
		}()
	}
	wg.Wait()
	if released, merged := w.status("status = 'pending' AND released_at IS NOT NULL"), w.status("status = 'merged'"); released != 10 || merged != 10 {
		t.Errorf("released = %d, merged = %d, want 10 and 10", released, merged)
	}
}
