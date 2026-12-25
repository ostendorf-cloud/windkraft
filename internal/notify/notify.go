// SPDX-License-Identifier: Elastic-2.0

// Package notify tells users about a task that needs a person or is done,
// through the channels they set up: web push and one signed webhook.
//
// The engine stores a notification in the transaction of the change that
// caused it. One worker then makes a delivery for each channel of each user
// and sends it. The state of a delivery is in the database, so a failed send
// is tried again, also after a restart. Delivery is at least once.
//
// A notification of the engine can be held until a time: it gets no delivery
// before. The engine releases it earlier or drops it.
//
// The webhook sends at once. A push follows the level of the item: a normal one
// is not pushed, an urgent one goes out at once, and every other one waits for
// Release, which holds it back while the person is away or in quiet hours,
// drops what was answered and bundles what came within 5 minutes of a push.
//
// A further channel needs four things: a sender in Options.Channels, its value
// in the check of notification_deliveries.channel, its own expand query next to
// ExpandPushDeliveries, and released_at left null for everything but urgent.
// Release then handles it like push.
package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// The names of the channels, as the database holds them.
const (
	ChannelPush    = "push"
	ChannelWebhook = "webhook"
)

// Delivery is one notification on its way to one destination.
type Delivery struct {
	ID             uuid.UUID
	NotificationID uuid.UUID
	UserID         uuid.UUID
	Channel        string
	// PushSubscriptionID is set for the channel push. It is nil when the
	// subscription was removed.
	PushSubscriptionID *uuid.UUID
	// Attempt counts this try, from 1.
	Attempt int
}

// Message is what a channel sends.
type Message struct {
	engine.Notification
	// Count is how many notifications the message stands for: 1, or more when
	// others were merged into it. Notification is then one of them.
	Count int
}

// Result is what a channel reports about one send.
type Result struct {
	// OK: the receiver took the message.
	OK bool
	// Retry: the send failed in a way that may pass, so try again later.
	Retry bool
	// Gone: the destination does not exist any more. Do not try again.
	Gone bool
	// Detail is a short text for the user, such as "status 503". It never
	// names a URL or an endpoint.
	Detail string
}

// Channel sends a delivery. A channel must not block longer than its context.
type Channel interface {
	Send(ctx context.Context, d Delivery, m Message) Result
}

// Defaults of the worker.
const (
	// DefaultInterval is how often the worker looks when nobody wakes it.
	DefaultInterval = 30 * time.Second
	// MaxAttempts is how many times a delivery is sent at most.
	MaxAttempts = 7
	// Retention is how long a notification and its deliveries are kept.
	Retention = 30 * 24 * time.Hour

	batchSize       = 32
	parallel        = 8
	expandBatchSize = 100
	cleanupEvery    = time.Hour
	passTimeout     = 5 * time.Minute
	maxDetail       = 200
	maxTitle        = 200

	// bundleWindow is the shortest time between two pushes to a person that are
	// not urgent. What comes in between goes out as one.
	bundleWindow = 5 * time.Minute
)

// DefaultBackoff is the wait after the first, second and further failed sends.
var DefaultBackoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 12 * time.Hour}

// Options are the inputs of a Service.
type Options struct {
	Pool *pgxpool.Pool
	// Channels maps a channel name to its sender. A channel that is missing is
	// off: it gets no deliveries.
	Channels map[string]Channel
	Logger   *slog.Logger
	// Now, Interval and Backoff are injected for tests.
	Now      func() time.Time
	Interval time.Duration
	Backoff  []time.Duration
}

// Service stores notifications and sends them. It implements engine.Notifier.
type Service struct {
	pool     *pgxpool.Pool
	channels map[string]Channel
	logger   *slog.Logger
	now      func() time.Time
	interval time.Duration
	backoff  []time.Duration

	wake      chan struct{}
	startOnce sync.Once
	closeOnce sync.Once
	closed    chan struct{}
	done      chan struct{}
	started   bool
	mu        sync.Mutex
	cancel    context.CancelFunc
	lastClean time.Time
}

var _ engine.Notifier = (*Service)(nil)

// New returns a service. It sends nothing before Start or the first Wake.
func New(o Options) *Service {
	s := &Service{
		pool: o.Pool, channels: o.Channels, logger: o.Logger, now: o.Now, interval: o.Interval, backoff: o.Backoff,
		wake: make(chan struct{}, 1), closed: make(chan struct{}), done: make(chan struct{}),
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.interval <= 0 {
		s.interval = DefaultInterval
	}
	if len(s.backoff) == 0 {
		s.backoff = DefaultBackoff
	}
	return s
}

// Notify stores the notification in the transaction of the engine.
func (s *Service) Notify(ctx context.Context, tx *sqlcgen.Queries, n engine.Notification) error {
	var reason *string
	if n.Reason != "" {
		reason = &n.Reason
	}
	if n.Kind == engine.NotifyDone {
		n.Audience = gen.AttentionAudiencePerson
	}
	if n.Kind == engine.NotifyRunnerNotReady || n.Kind == engine.NotifyRunnerDisconnected {
		if err := tx.InsertRunnerNotification(ctx, sqlcgen.InsertRunnerNotificationParams{
			Kind: string(n.Kind), Cause: reason, Since: n.Since,
			RunnerID: n.RunnerID, Title: cut(n.Title, maxTitle), CreatedAt: n.OccurredAt, Audience: string(n.Audience),
		}); err != nil {
			return fmt.Errorf("insert runner notification: %w", err)
		}
		return nil
	}
	var level *string
	if n.Level != "" {
		level = ptr(string(n.Level))
	}
	p := sqlcgen.InsertNotificationParams{
		Level: level, Audience: string(n.Audience),
		Kind: string(n.Kind), Reason: reason,
		Title: n.Title, CreatedAt: n.OccurredAt, HeldUntil: n.HeldUntil,
	}
	if n.TaskID != uuid.Nil {
		p.TaskID, p.ProjectID, p.TaskNumber = &n.TaskID, &n.ProjectID, &n.TaskNumber
	}
	if n.Secret != nil {
		secret, err := json.Marshal(n.Secret)
		if err != nil {
			return fmt.Errorf("encode the caught secret: %w", err)
		}
		p.Secret = secret
	}
	if n.Orchestrator != nil {
		raw, err := json.Marshal(n.Orchestrator)
		if err != nil {
			return fmt.Errorf("encode the state of the orchestrator: %w", err)
		}
		p.Orchestrator = raw
	}
	if _, err := tx.InsertNotification(ctx, p); err != nil {
		return fmt.Errorf("insert notification: %w", err)
	}
	return nil
}

// Wake asks the worker to look now. It never blocks. The first call starts
// the worker.
func (s *Service) Wake() {
	s.Start(context.Background())
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Start runs the worker until ctx ends or Close is called. It looks at once,
// so deliveries that were pending when the server stopped go out. A second
// call does nothing, and so does a call after Close.
func (s *Service) Start(ctx context.Context) {
	s.startOnce.Do(func() {
		select {
		case <-s.closed:
			return
		default:
		}
		ctx, cancel := context.WithCancel(ctx)
		s.mu.Lock()
		s.cancel, s.started = cancel, true
		s.mu.Unlock()
		go s.work(ctx)
	})
}

// Close stops the worker after the pass that runs, or when the context ends.
func (s *Service) Close(ctx context.Context) {
	s.closeOnce.Do(func() { close(s.closed) })
	s.startOnce.Do(func() {}) // No worker starts after this.
	s.mu.Lock()
	started, cancel := s.started, s.cancel
	s.mu.Unlock()
	if !started {
		return
	}
	select {
	case <-s.done:
	case <-ctx.Done():
		cancel()
		<-s.done
	}
}

func (s *Service) work(ctx context.Context) {
	defer close(s.done)
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		s.pass(ctx)
		select {
		case <-s.wake:
		case <-ticker.C:
		case <-s.closed:
			return
		case <-ctx.Done():
			return
		}
	}
}

// pass makes the deliveries of new notifications, releases the pushes whose
// turn came, sends what is due and removes what is old.
func (s *Service) pass(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, passTimeout)
	defer cancel()
	if err := s.Expand(ctx); err != nil {
		s.logger.ErrorContext(ctx, "notify: expand", "error", err)
		return
	}
	if err := s.Release(ctx); err != nil {
		// What is released already, and every webhook, still goes out.
		s.logger.ErrorContext(ctx, "notify: release", "error", err)
	}
	for ctx.Err() == nil {
		n, err := s.SendDue(ctx)
		if err != nil {
			s.logger.ErrorContext(ctx, "notify: send", "error", err)
			break
		}
		if n < batchSize {
			break
		}
	}
	if now := s.now(); now.Sub(s.lastClean) >= cleanupEvery {
		s.lastClean = now
		if n, err := sqlcgen.New(s.pool).DeleteOldNotifications(ctx, now.Add(-Retention)); err != nil {
			s.logger.ErrorContext(ctx, "notify: delete old notifications", "error", err)
		} else if n > 0 {
			s.logger.InfoContext(ctx, "notify: deleted old notifications", "count", n)
		}
	}
}

// Expand makes the deliveries of the notifications that have none yet: one for
// each push subscription and one for each enabled webhook. Running it twice
// makes each delivery once. It applies the daily limit of urgent ones first.
func (s *Service) Expand(ctx context.Context) error {
	for {
		var count int
		now := s.now()
		err := db.InTx(ctx, s.pool, func(q *sqlcgen.Queries) error {
			ids, err := q.LockUnexpandedNotifications(ctx, sqlcgen.LockUnexpandedNotificationsParams{At: now, MaxRows: expandBatchSize})
			if err != nil {
				return fmt.Errorf("lock notifications: %w", err)
			}
			count = len(ids)
			if count == 0 {
				return nil
			}
			if err := limitUrgent(ctx, q, ids, now); err != nil {
				return err
			}
			if _, ok := s.channels[ChannelPush]; ok {
				if err := q.ExpandPushDeliveries(ctx, sqlcgen.ExpandPushDeliveriesParams{At: now, Ids: ids}); err != nil {
					return fmt.Errorf("expand push deliveries: %w", err)
				}
			}
			if _, ok := s.channels[ChannelWebhook]; ok {
				if err := q.ExpandWebhookDeliveries(ctx, sqlcgen.ExpandWebhookDeliveriesParams{At: now, Ids: ids}); err != nil {
					return fmt.Errorf("expand webhook deliveries: %w", err)
				}
			}
			if err := q.MarkNotificationsExpanded(ctx, sqlcgen.MarkNotificationsExpandedParams{At: ptr(now), Ids: ids}); err != nil {
				return fmt.Errorf("mark notifications expanded: %w", err)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if count < expandBatchSize {
			return nil
		}
	}
}

// limitUrgent keeps the oldest urgent notifications of the batch urgent while
// the limit has room, and makes the others important.
func limitUrgent(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID, now time.Time) error {
	urgent, err := q.HasUrgent(ctx, ids)
	if err != nil {
		return fmt.Errorf("look for urgent notifications: %w", err)
	}
	if !urgent {
		return nil
	}
	// Held until the transaction ends: another server counts after this one.
	if err := q.LockUrgentLimit(ctx); err != nil {
		return fmt.Errorf("lock the urgent limit: %w", err)
	}
	used, err := q.CountUrgent(ctx, now.Add(-engine.UrgentWindow))
	if err != nil {
		return fmt.Errorf("count urgent notifications: %w", err)
	}
	keep := int32(max(0, engine.MaxUrgent-used)) //nolint:gosec // At most engine.MaxUrgent.
	if err := q.DemoteUrgent(ctx, sqlcgen.DemoteUrgentParams{Ids: ids, Keep: keep}); err != nil {
		return fmt.Errorf("demote urgent notifications: %w", err)
	}
	return nil
}

// Release gives the pushes that wait and are due their turn, one person at a
// time. It skips what is not needed any more, holds back what a person who is
// away or in quiet hours would get, keeps 5 minutes between two pushes and
// merges what came in between.
func (s *Service) Release(ctx context.Context) error {
	now := s.now()
	users, err := sqlcgen.New(s.pool).ListUsersToRelease(ctx, now)
	if err != nil {
		return fmt.Errorf("list users: %w", err)
	}
	for _, user := range users {
		err := db.InTx(ctx, s.pool, func(q *sqlcgen.Queries) error { return s.releaseUser(ctx, q, user, now) })
		if err != nil {
			return fmt.Errorf("release the pushes of user %s: %w", user, err)
		}
	}
	return nil
}

func (s *Service) releaseUser(ctx context.Context, q *sqlcgen.Queries, user uuid.UUID, now time.Time) error {
	row, err := q.LockUserToRelease(ctx, user)
	if db.IsNoRows(err) {
		return nil // Another server has it.
	}
	if err != nil {
		return fmt.Errorf("lock user: %w", err)
	}
	if err := q.SkipDeliveries(ctx, sqlcgen.SkipDeliveriesParams{UserID: user, At: now}); err != nil {
		return fmt.Errorf("skip deliveries: %w", err)
	}
	// Nothing is moved, so a changed setting counts from the next pass.
	if row.AwayUntil != nil && now.Before(*row.AwayUntil) {
		return nil
	}
	if row.QuietFrom != nil && row.QuietTo != nil && row.QuietTimeZone != nil {
		zone, err := time.LoadLocation(*row.QuietTimeZone)
		if err != nil {
			s.logger.WarnContext(ctx, "notify: unknown time zone, quiet hours are ignored", "user_id", user, "time_zone", *row.QuietTimeZone)
		} else if quiet(now, int(*row.QuietFrom), int(*row.QuietTo), zone) {
			return nil
		}
	}
	recent, err := q.ReleasedSince(ctx, sqlcgen.ReleasedSinceParams{UserID: user, Since: now.Add(-bundleWindow)})
	if err != nil {
		return fmt.Errorf("look for the last push: %w", err)
	}
	if recent {
		return nil
	}
	if err := q.ReleaseDeliveries(ctx, sqlcgen.ReleaseDeliveriesParams{UserID: user, At: now}); err != nil {
		return fmt.Errorf("release deliveries: %w", err)
	}
	return nil
}

// SendDue claims the released deliveries that are due, sends them and records
// the results. It returns how many it claimed.
func (s *Service) SendDue(ctx context.Context) (int, error) {
	q := sqlcgen.New(s.pool)
	rows, err := q.ClaimDeliveries(ctx, sqlcgen.ClaimDeliveriesParams{ClaimedAt: s.now(), MaxRows: batchSize})
	if err != nil {
		return 0, fmt.Errorf("claim deliveries: %w", err)
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, parallel)
	for _, row := range rows {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			s.deliver(ctx, q, row)
		}()
	}
	wg.Wait()
	return len(rows), nil
}

func (s *Service) deliver(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.ClaimDeliveriesRow) {
	d := Delivery{
		ID: row.ID, NotificationID: row.NotificationID, UserID: row.UserID, Channel: row.Channel,
		PushSubscriptionID: row.PushSubscriptionID, Attempt: int(row.Attempts),
	}
	n := engine.Notification{
		Kind: engine.NotificationKind(row.Kind), TaskID: deref(row.TaskID), ProjectID: deref(row.ProjectID), TaskNumber: deref(row.TaskNumber),
		RunnerID: deref(row.RunnerID), Title: row.Title, OccurredAt: row.OccurredAt, Since: row.Since,
	}
	if row.Secret != nil {
		if err := json.Unmarshal(row.Secret, &n.Secret); err != nil {
			s.logger.ErrorContext(ctx, "notify: read the caught secret", "notification_id", row.NotificationID, "error", err)
		}
	}
	if row.Orchestrator != nil {
		if err := json.Unmarshal(row.Orchestrator, &n.Orchestrator); err != nil {
			s.logger.ErrorContext(ctx, "notify: read the state of the orchestrator", "notification_id", row.NotificationID, "error", err)
		}
	}
	if row.Reason != nil {
		n.Reason = *row.Reason
	}
	n.Level = engine.Level(deref(row.Level))
	var res Result
	if ch, ok := s.channels[row.Channel]; ok {
		res = ch.Send(ctx, d, Message{Notification: n, Count: 1 + int(row.Merged)})
	} else {
		res = Result{Gone: true, Detail: "channel off"}
	}
	// A push that is not urgent is checked again before the next try.
	recheck := d.Channel != ChannelWebhook && n.Level != engine.LevelUrgent
	if err := s.record(ctx, q, d, recheck, res); err != nil {
		// The lease runs out and the delivery is sent again.
		s.logger.ErrorContext(ctx, "notify: record the result", "delivery_id", d.ID, "error", err)
	}
}

// record saves what a send came to.
func (s *Service) record(ctx context.Context, q *sqlcgen.Queries, d Delivery, recheck bool, res Result) error {
	detail := cut(res.Detail, maxDetail)
	switch {
	case res.OK:
		return q.MarkDelivered(ctx, sqlcgen.MarkDeliveredParams{ID: d.ID, At: ptr(s.now())})
	case res.Gone:
		return q.MarkFailed(ctx, sqlcgen.MarkFailedParams{ID: d.ID, LastError: ptr("gone")})
	case res.Retry && d.Attempt < MaxAttempts:
		wait := s.backoff[min(d.Attempt-1, len(s.backoff)-1)]
		if recheck {
			return q.MarkRetryUnreleased(ctx, sqlcgen.MarkRetryUnreleasedParams{ID: d.ID, NextAttemptAt: s.now().Add(wait), LastError: &detail})
		}
		return q.MarkRetry(ctx, sqlcgen.MarkRetryParams{ID: d.ID, NextAttemptAt: s.now().Add(wait), LastError: &detail})
	default:
		s.logger.WarnContext(ctx, "notify: giving up", "delivery_id", d.ID, "channel", d.Channel, "user_id", d.UserID, "attempts", d.Attempt)
		return q.MarkFailed(ctx, sqlcgen.MarkFailedParams{ID: d.ID, LastError: &detail})
	}
}

func ptr[T any](v T) *T { return &v }

// deref is the value of a column that may be null, or the zero value.
func deref[T any](p *T) T {
	var v T
	if p != nil {
		v = *p
	}
	return v
}

// cut shortens a text to n characters.
func cut(t string, n int) string {
	r := []rune(t)
	if len(r) > n {
		return string(r[:n])
	}
	return t
}
