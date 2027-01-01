// SPDX-License-Identifier: Elastic-2.0

package notify_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Run(m))
}

// fake is a channel whose answers a test scripts. The last answer repeats.
type fake struct {
	mu      sync.Mutex
	results []notify.Result
	calls   []notify.Delivery
	notes   []notify.Message
}

func (f *fake) Send(_ context.Context, d notify.Delivery, m notify.Message) notify.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, d)
	f.notes = append(f.notes, m)
	i := min(len(f.calls)-1, len(f.results)-1)
	return f.results[i]
}

func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// clock is a time a test moves.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// world is a database with one task, and a clock.
type world struct {
	t       *testing.T
	pool    *pgxpool.Pool
	task    uuid.UUID
	project uuid.UUID
	clock   *clock
	users   int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), dbtest.NewMigrated(t))
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	w := &world{t: t, pool: pool, clock: &clock{at: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)}}
	wf := w.insert(`INSERT INTO workflows (name) VALUES ('w') RETURNING id`)
	revision := w.insert(`INSERT INTO workflow_revisions (workflow_id, number, document) VALUES ($1, 1,
		'{"shape":3,"rules":"","steps":[{"key":"q","name":"Q","type":"queue","outcomes":[{"key":"go","to":"next"}]}]}') RETURNING id`, wf)
	w.exec(`UPDATE workflows SET revision_id = $1 WHERE id = $2`, revision, wf)
	w.project = w.insert(`INSERT INTO projects (name, repository_url, workflow_id) VALUES ('p', 'https://github.com/o/r', $1) RETURNING id`, wf)
	w.task = w.insert(`INSERT INTO tasks (project_id, title, state, created_by) VALUES ($1, 'A task', 'new', 'agent') RETURNING id`, w.project)
	return w
}

func (w *world) insert(sql string, args ...any) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.pool.QueryRow(w.t.Context(), sql, args...).Scan(&id); err != nil {
		w.t.Fatalf("seed %q: %v", sql, err)
	}
	return id
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatalf("exec %q: %v", sql, err)
	}
}

func (w *world) user() uuid.UUID {
	w.t.Helper()
	w.users++
	return w.insert(`INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at)
		VALUES (uuidv7(), $1, $2, 'https://example.com/a.png', now(), now()) RETURNING id`, w.users, fmt.Sprintf("u%d", w.users))
}

func (w *world) subscription(user uuid.UUID, endpoint string) {
	w.t.Helper()
	w.exec(`INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, locale) VALUES ($1, $2, 'k', 'a', 'en-US')`, user, endpoint)
}

func (w *world) webhook(user uuid.UUID, enabled bool) {
	w.t.Helper()
	w.exec(`INSERT INTO user_webhooks (user_id, url, secret, enabled) VALUES ($1, 'https://example.com/h', 's', $2)`, user, enabled)
}

// service builds a dispatcher with the fake as both channels.
func (w *world) service(ch *fake) *notify.Service {
	w.t.Helper()
	return w.serviceWithInterval(ch, 50*time.Millisecond)
}

func (w *world) serviceWithInterval(ch *fake, interval time.Duration) *notify.Service {
	w.t.Helper()
	return notify.New(notify.Options{
		Pool: w.pool, Channels: map[string]notify.Channel{notify.ChannelPush: ch, notify.ChannelWebhook: ch},
		Logger: slog.New(slog.DiscardHandler), Now: w.clock.now, Interval: interval,
	})
}

// notification stores one notification the way the engine does.
func (w *world) notification(s *notify.Service, kind engine.NotificationKind, at time.Time) {
	w.t.Helper()
	n := engine.Notification{Kind: kind, TaskID: w.task, ProjectID: w.project, TaskNumber: 7, Title: "A task", OccurredAt: at}
	if kind == engine.NotifyNeedsPerson {
		n.Audience = "person"
		n.Reason, n.Level = engine.ReasonHumanStep, engine.LevelImportant
	}
	if err := s.Notify(w.t.Context(), sqlcgen.New(w.pool), n); err != nil {
		w.t.Fatalf("Notify: %v", err)
	}
}

func (w *world) count(sql string) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.t.Context(), sql).Scan(&n); err != nil {
		w.t.Fatalf("count %q: %v", sql, err)
	}
	return n
}

func (w *world) deliveryStatus() (status string, attempts int, next time.Time, lastError *string) {
	w.t.Helper()
	err := w.pool.QueryRow(w.t.Context(), `SELECT status, attempts, next_attempt_at, last_error FROM notification_deliveries`).Scan(&status, &attempts, &next, &lastError)
	if err != nil {
		w.t.Fatalf("read delivery: %v", err)
	}
	return status, attempts, next, lastError
}

func TestOrchestratorDeliveriesRequireOptIn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a, b := w.user(), w.user()
	w.subscription(a, "https://push.example.com/a")
	w.subscription(b, "https://push.example.com/b")
	w.webhook(a, true)
	w.webhook(b, true)
	w.exec("UPDATE users SET notify_orchestrator = true WHERE id = $1", b)
	s := w.service(&fake{results: []notify.Result{{OK: true}}})
	n := engine.Notification{
		Kind: engine.NotifyNeedsPerson, Reason: engine.ReasonNeedsAttention, Audience: "orchestrator",
		TaskID: w.task, ProjectID: w.project, TaskNumber: 7, Title: "A task", OccurredAt: w.clock.now(),
	}
	if err := s.Notify(t.Context(), sqlcgen.New(w.pool), n); err != nil {
		t.Fatal(err)
	}
	if err := s.Expand(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w.count("SELECT count(*) FROM notification_deliveries") != 2 ||
		w.count("SELECT count(*) FROM notification_deliveries d JOIN users u ON d.user_id = u.id WHERE NOT u.notify_orchestrator") != 0 {
		t.Fatal("expected only the opted in user's push and webhook")
	}
}

func TestExpandTwiceMakesEachDeliveryOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a, b, c := w.user(), w.user(), w.user()
	w.subscription(a, "https://push.example.com/1")
	w.subscription(a, "https://push.example.com/2")
	w.subscription(b, "https://push.example.com/3")
	w.webhook(a, true)
	w.webhook(b, false) // Off: no delivery.
	_ = c               // No channel at all.
	s := w.service(&fake{results: []notify.Result{{OK: true}}})
	w.notification(s, engine.NotifyNeedsPerson, w.clock.now())

	for range 2 {
		if err := s.Expand(t.Context()); err != nil {
			t.Fatalf("Expand: %v", err)
		}
	}
	if n := w.count(`SELECT count(*) FROM notification_deliveries WHERE channel = 'push'`); n != 3 {
		t.Errorf("push deliveries = %d, want 3", n)
	}
	if n := w.count(`SELECT count(*) FROM notification_deliveries WHERE channel = 'webhook'`); n != 1 {
		t.Errorf("webhook deliveries = %d, want 1", n)
	}
	if n := w.count(`SELECT count(*) FROM notifications WHERE expanded_at IS NOT NULL`); n != 1 {
		t.Errorf("expanded notifications = %d, want 1", n)
	}

	// Even when the row is marked open again, the unique indexes hold.
	w.exec(`UPDATE notifications SET expanded_at = NULL`)
	if err := s.Expand(t.Context()); err != nil {
		t.Fatalf("Expand again: %v", err)
	}
	if n := w.count(`SELECT count(*) FROM notification_deliveries`); n != 4 {
		t.Errorf("deliveries after a second expansion = %d, want 4", n)
	}
}

// The last delivery of a webhook is read by write_order, so one batch numbers
// its deliveries in the order of their notifications.
func TestDeliveriesOfOneBatchKeepTheOrderOfTheirNotifications(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.webhook(w.user(), true)
	s := w.service(&fake{})
	// The newer notification is stored first.
	newer := w.clock.now()
	w.notification(s, engine.NotifyNeedsPerson, newer)
	w.notification(s, engine.NotifyDone, newer.Add(-time.Minute))
	if err := s.Expand(t.Context()); err != nil {
		t.Fatalf("Expand: %v", err)
	}
	got := w.count(`SELECT count(*) FROM notification_deliveries o, notification_deliveries n, notifications a, notifications b
		WHERE a.id = o.notification_id AND b.id = n.notification_id AND a.created_at < b.created_at AND o.write_order < n.write_order`)
	if got != 1 {
		t.Errorf("pairs of deliveries in the order of their notifications = %d, want 1", got)
	}
}

func TestPushIsOffWithoutTheChannel(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.user()
	w.subscription(a, "https://push.example.com/1")
	s := notify.New(notify.Options{Pool: w.pool, Channels: map[string]notify.Channel{notify.ChannelWebhook: &fake{}}, Logger: slog.New(slog.DiscardHandler), Now: w.clock.now})
	w.notification(s, engine.NotifyDone, w.clock.now())
	if err := s.Expand(t.Context()); err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if n := w.count(`SELECT count(*) FROM notification_deliveries`); n != 0 {
		t.Errorf("deliveries = %d, want 0 while push is off", n)
	}
}

func TestResults(t *testing.T) {
	t.Parallel()
	t.Run("ok is delivered", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.webhook(w.user(), true)
		ch := &fake{results: []notify.Result{{OK: true}}}
		s := w.service(ch)
		w.notification(s, engine.NotifyDone, w.clock.now())
		if err := s.Expand(t.Context()); err != nil {
			t.Fatal(err)
		}
		if n, err := s.SendDue(t.Context()); err != nil || n != 1 {
			t.Fatalf("SendDue = %d, %v", n, err)
		}
		status, attempts, _, lastErr := w.deliveryStatus()
		if status != "delivered" || attempts != 1 || lastErr != nil {
			t.Errorf("status = %s, attempts = %d, error = %v", status, attempts, lastErr)
		}
		if n := w.count(`SELECT count(*) FROM notification_deliveries WHERE delivered_at IS NOT NULL`); n != 1 {
			t.Errorf("delivered_at not set")
		}
		if got := ch.notes[0]; got.Kind != engine.NotifyDone || got.TaskNumber != 7 || got.Title != "A task" || got.TaskID != w.task {
			t.Errorf("notification sent = %+v", got)
		}
		// Nothing is due any more.
		w.clock.advance(24 * time.Hour)
		if n, _ := s.SendDue(t.Context()); n != 0 {
			t.Errorf("a delivered delivery was claimed again")
		}
	})
	t.Run("retry waits for the backoff", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.webhook(w.user(), true)
		ch := &fake{results: []notify.Result{{Retry: true, Detail: "status 503"}}}
		s := w.service(ch)
		w.notification(s, engine.NotifyNeedsPerson, w.clock.now())
		if err := s.Expand(t.Context()); err != nil {
			t.Fatal(err)
		}
		for i, wait := range notify.DefaultBackoff {
			start := w.clock.now()
			if n, err := s.SendDue(t.Context()); err != nil || n != 1 {
				t.Fatalf("try %d: SendDue = %d, %v", i+1, n, err)
			}
			status, attempts, next, lastErr := w.deliveryStatus()
			if status != "pending" || attempts != i+1 || !next.Equal(start.Add(wait)) || lastErr == nil || *lastErr != "status 503" {
				t.Fatalf("try %d: status = %s, attempts = %d, next = %v (want %v), error = %v", i+1, status, attempts, next, start.Add(wait), lastErr)
			}
			// Before the time is up it is not claimed.
			if n, _ := s.SendDue(t.Context()); n != 0 {
				t.Fatalf("try %d: claimed before the backoff ended", i+1)
			}
			w.clock.advance(wait)
		}
		// The 7th failure is the last.
		if n, err := s.SendDue(t.Context()); err != nil || n != 1 {
			t.Fatalf("last try: SendDue = %d, %v", n, err)
		}
		status, attempts, _, lastErr := w.deliveryStatus()
		if status != "failed" || attempts != notify.MaxAttempts || lastErr == nil || *lastErr != "status 503" {
			t.Errorf("status = %s, attempts = %d, error = %v", status, attempts, lastErr)
		}
		w.clock.advance(48 * time.Hour)
		if n, _ := s.SendDue(t.Context()); n != 0 {
			t.Errorf("a failed delivery was claimed again")
		}
	})
	t.Run("a refusal fails at once", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.webhook(w.user(), true)
		s := w.service(&fake{results: []notify.Result{{Detail: "status 400"}}})
		w.notification(s, engine.NotifyDone, w.clock.now())
		_ = s.Expand(t.Context())
		_, _ = s.SendDue(t.Context())
		if status, attempts, _, lastErr := w.deliveryStatus(); status != "failed" || attempts != 1 || lastErr == nil || *lastErr != "status 400" {
			t.Errorf("status = %s, attempts = %d, error = %v", status, attempts, lastErr)
		}
	})
	t.Run("gone fails with gone", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.webhook(w.user(), true)
		s := w.service(&fake{results: []notify.Result{{Gone: true, Detail: "status 410"}}})
		w.notification(s, engine.NotifyDone, w.clock.now())
		_ = s.Expand(t.Context())
		_, _ = s.SendDue(t.Context())
		if status, _, _, lastErr := w.deliveryStatus(); status != "failed" || lastErr == nil || *lastErr != "gone" {
			t.Errorf("status = %s, error = %v", status, lastErr)
		}
	})
	t.Run("a long detail is cut", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.webhook(w.user(), true)
		long := make([]byte, 500)
		for i := range long {
			long[i] = 'x'
		}
		s := w.service(&fake{results: []notify.Result{{Retry: true, Detail: string(long)}}})
		w.notification(s, engine.NotifyDone, w.clock.now())
		_ = s.Expand(t.Context())
		_, _ = s.SendDue(t.Context())
		if _, _, _, lastErr := w.deliveryStatus(); lastErr == nil || len(*lastErr) != 200 {
			t.Errorf("error = %v", lastErr)
		}
	})
}

func TestALeaseKeepsTwoWorkersApart(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.webhook(w.user(), true)
	first, second := &fake{results: []notify.Result{{OK: true}}}, &fake{results: []notify.Result{{OK: true}}}
	a, b := w.service(first), w.service(second)
	w.notification(a, engine.NotifyDone, w.clock.now())
	if err := a.Expand(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Server A claims the delivery and dies before it records the result.
	q := sqlcgen.New(w.pool)
	claimed, err := q.ClaimDeliveries(t.Context(), sqlcgen.ClaimDeliveriesParams{ClaimedAt: w.clock.now(), MaxRows: 32})
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim = %d, %v", len(claimed), err)
	}
	// Server B finds nothing while the lease runs.
	if n, err := b.SendDue(t.Context()); err != nil || n != 0 {
		t.Fatalf("B claimed %d, %v during the lease", n, err)
	}
	w.clock.advance(3 * time.Minute)
	if n, err := b.SendDue(t.Context()); err != nil || n != 1 {
		t.Fatalf("B claimed %d, %v after the lease", n, err)
	}
	if status, attempts, _, _ := w.deliveryStatus(); status != "delivered" || attempts != 2 {
		t.Errorf("status = %s, attempts = %d", status, attempts)
	}
}

func TestParallelClaimsShareTheWork(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for range 20 {
		w.webhook(w.user(), true)
	}
	s := w.service(&fake{results: []notify.Result{{OK: true}}})
	w.notification(s, engine.NotifyDone, w.clock.now())
	if err := s.Expand(t.Context()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := map[uuid.UUID]int{}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows, err := sqlcgen.New(w.pool).ClaimDeliveries(t.Context(), sqlcgen.ClaimDeliveriesParams{ClaimedAt: w.clock.now(), MaxRows: 8})
			if err != nil {
				t.Errorf("claim: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			for _, r := range rows {
				seen[r.ID]++
			}
		}()
	}
	wg.Wait()
	for id, n := range seen {
		if n != 1 {
			t.Errorf("delivery %s claimed %d times", id, n)
		}
	}
	if len(seen) != 20 {
		t.Errorf("claimed %d deliveries, want 20", len(seen))
	}
}

func TestARestartPicksUpPendingDeliveries(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.webhook(w.user(), true)
	before := w.service(&fake{results: []notify.Result{{Retry: true, Detail: "status 503"}}})
	w.notification(before, engine.NotifyNeedsPerson, w.clock.now())
	if err := before.Expand(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := before.SendDue(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The server stops. The delivery waits in the database.
	if status, _, _, _ := w.deliveryStatus(); status != "pending" {
		t.Fatalf("status = %s, want pending", status)
	}
	w.clock.advance(time.Hour)

	ch := &fake{results: []notify.Result{{OK: true}}}
	after := w.service(ch)
	after.Start(context.Background())
	t.Cleanup(func() { after.Close(context.WithoutCancel(t.Context())) })
	deadline := time.Now().Add(10 * time.Second)
	for ch.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	// Close waits for the pass that ends, so the result is recorded.
	after.Close(context.WithoutCancel(t.Context()))
	if status, attempts, _, _ := w.deliveryStatus(); status != "delivered" || attempts != 2 {
		t.Errorf("status = %s, attempts = %d, want delivered after 2", status, attempts)
	}
}

func TestWakeSendsANewNotification(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.webhook(w.user(), true)
	ch := &fake{results: []notify.Result{{OK: true}, {OK: true}}}
	s := w.serviceWithInterval(ch, time.Hour)
	t.Cleanup(func() { s.Close(context.WithoutCancel(t.Context())) })
	waitDelivered := func(want int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			n := w.count("SELECT count(*) FROM notification_deliveries WHERE status = 'delivered' AND attempts = 1")
			if n == want && ch.count() == want {
				return
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				t.Fatalf("sends = %d, delivered in one attempt = %d, want %d each", ch.count(), n, want)
			}
		}
	}
	w.notification(s, engine.NotifyDone, w.clock.now())
	s.Start(t.Context())
	waitDelivered(1)
	w.notification(s, engine.NotifyNeedsPerson, w.clock.now())
	s.Wake()
	waitDelivered(2)
}

func TestOldNotificationsAreDeleted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.webhook(w.user(), true)
	ch := &fake{results: []notify.Result{{OK: true}}}
	s := w.service(ch)
	now := w.clock.now()
	w.notification(s, engine.NotifyDone, now.Add(-31*24*time.Hour))
	w.notification(s, engine.NotifyDone, now.Add(-29*24*time.Hour))
	if err := s.Expand(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Start(context.Background())
	deadline := time.Now().Add(10 * time.Second)
	for w.count(`SELECT count(*) FROM notifications`) > 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	s.Close(context.WithoutCancel(t.Context()))
	if n := w.count(`SELECT count(*) FROM notifications`); n != 1 {
		t.Errorf("notifications = %d, want 1", n)
	}
	// The deliveries of the old one went with it.
	if n := w.count(`SELECT count(*) FROM notification_deliveries`); n != 1 {
		t.Errorf("deliveries = %d, want 1", n)
	}
}

func TestADeliveryOfAnUnknownChannelFails(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	user := w.user()
	w.subscription(user, "https://push.example.com/1")
	both := w.service(&fake{results: []notify.Result{{OK: true}}})
	w.notification(both, engine.NotifyDone, w.clock.now())
	if err := both.Expand(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := both.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Push is switched off after the delivery was made.
	off := notify.New(notify.Options{Pool: w.pool, Channels: map[string]notify.Channel{}, Logger: slog.New(slog.DiscardHandler), Now: w.clock.now})
	if _, err := off.SendDue(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status, _, _, lastErr := w.deliveryStatus(); status != "failed" || lastErr == nil {
		t.Errorf("status = %s, error = %v", status, lastErr)
	}
}

// A message about a runner goes to the push of the users who take orchestrator
// items, and to no webhook of a user.
func TestARunnerThatIsNotReadyIsPushedToOptedInUsersOnly(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a, b := w.user(), w.user()
	w.subscription(a, "https://push.example.com/a")
	w.subscription(b, "https://push.example.com/b")
	w.webhook(a, true)
	w.webhook(b, true)
	w.exec("UPDATE users SET notify_orchestrator = true WHERE id = $1", b)
	runner := w.insert(`INSERT INTO runners (id, name, token_hash) VALUES (uuidv7(), 'box', sha256('box')) RETURNING id`)
	ch := &fake{results: []notify.Result{{OK: true}}}
	s := w.service(ch)
	n := engine.Notification{
		Kind: engine.NotifyRunnerNotReady, Reason: "login", Audience: "orchestrator", RunnerID: runner, Title: "box", OccurredAt: w.clock.now(),
	}
	if err := s.Notify(t.Context(), sqlcgen.New(w.pool), n); err != nil {
		t.Fatal(err)
	}
	if err := s.Expand(t.Context()); err != nil {
		t.Fatal(err)
	}
	if total, push := w.count("SELECT count(*) FROM notification_deliveries"), w.count(`SELECT count(*) FROM notification_deliveries d
		JOIN users u ON d.user_id = u.id WHERE u.notify_orchestrator AND d.channel = 'push'`); total != 1 || push != 1 {
		t.Fatalf("deliveries = %d, pushes to the orchestrator = %d", total, push)
	}
	if err := s.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if sent, err := s.SendDue(t.Context()); err != nil || sent != 1 {
		t.Fatalf("SendDue = %d, %v", sent, err)
	}
	if status, _, _, _ := w.deliveryStatus(); status != "delivered" {
		t.Errorf("status = %s", status)
	}
}

func TestARunnerThatIsNotConnectedIsPushedWithoutAUserWebhook(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a, b := w.user(), w.user()
	w.subscription(a, "https://push.example.com/a")
	w.subscription(b, "https://push.example.com/b")
	w.webhook(a, true)
	w.webhook(b, true)
	w.exec("UPDATE users SET notify_orchestrator = true WHERE id = $1", b)
	runner := w.insert(`INSERT INTO runners (id, name, token_hash) VALUES (uuidv7(), 'box', sha256('box')) RETURNING id`)
	ch := &fake{results: []notify.Result{{OK: true}}}
	s := w.service(ch)
	since := w.clock.now().Add(-10 * time.Minute)
	n := engine.Notification{
		Kind: engine.NotifyRunnerDisconnected, Audience: "orchestrator", RunnerID: runner, Title: "box",
		Since: &since, OccurredAt: w.clock.now(),
	}
	if err := s.Notify(t.Context(), sqlcgen.New(w.pool), n); err != nil {
		t.Fatal(err)
	}
	if err := s.Expand(t.Context()); err != nil {
		t.Fatal(err)
	}
	if total, push := w.count("SELECT count(*) FROM notification_deliveries"), w.count(`SELECT count(*) FROM notification_deliveries d
		JOIN users u ON d.user_id = u.id WHERE u.notify_orchestrator AND d.channel = 'push'`); total != 1 || push != 1 {
		t.Fatalf("deliveries = %d, pushes to the person with the switch = %d", total, push)
	}
	if err := s.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if sent, err := s.SendDue(t.Context()); err != nil || sent != 1 {
		t.Fatalf("SendDue = %d, %v", sent, err)
	}
	if got := ch.notes[0]; got.Kind != engine.NotifyRunnerDisconnected || got.RunnerID != runner || got.Title != "box" ||
		got.Since == nil || !got.Since.Equal(since) {
		t.Errorf("message = %+v", got)
	}
}
