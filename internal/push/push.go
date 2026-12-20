// SPDX-License-Identifier: Elastic-2.0

// Package push sends web push messages for new inbox items and serves the
// subscription endpoints. Push is off when no VAPID key pair is configured.
package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"syscall"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// Options are the inputs of a Service.
type Options struct {
	Pool *pgxpool.Pool
	// PublicKey and PrivateKey are the VAPID key pair. Without them push is off.
	PublicKey  string
	PrivateKey string
	// Subject names the sender in the VAPID token: a mailto: or https: address.
	Subject string
	Logger  *slog.Logger
	// Client sends the requests to the push services. The default refuses
	// addresses on private networks and does not follow redirects.
	Client webpush.HTTPClient
}

// Service sends push messages and serves the endpoints.
type Service struct {
	pool    *pgxpool.Pool
	public  string
	private string
	subject string
	logger  *slog.Logger
	client  webpush.HTTPClient

	// queue hands the items to one worker, so no caller waits for a push service.
	queue    chan uuid.UUID
	startMu  sync.Once
	closed   chan struct{}
	done     chan struct{}
	dropOnce sync.Once
}

// queueSize bounds the inbox items that wait for the worker.
const queueSize = 256

// New returns a service. A service without keys is off: it sends nothing and
// answers the config endpoint with an empty key.
func New(o Options) *Service {
	s := &Service{
		pool: o.Pool, public: o.PublicKey, private: o.PrivateKey, subject: o.Subject, logger: o.Logger, client: o.Client,
		queue: make(chan uuid.UUID, queueSize), closed: make(chan struct{}), done: make(chan struct{}),
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.client == nil {
		s.client = safeClient()
	}
	return s
}

// Enabled reports whether push is on.
func (s *Service) Enabled() bool { return s.public != "" && s.private != "" }

// safeClient makes requests that cannot reach private networks: the address a
// subscriber names is a request the server makes for them.
func safeClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if !publicAddress(ip) {
				return errors.New("the address is not public")
			}
			return nil
		},
	}
	return &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{DialContext: dialer.DialContext, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// notPublic are the ranges the standard library does not call private but the
// server must not reach: shared address space (RFC 6598), the NAT64 prefix
// and the translated prefix of the same.
var notPublic = []*net.IPNet{
	mustCIDR("100.64.0.0/10"),
	mustCIDR("64:ff9b::/96"),
	mustCIDR("64:ff9b:1::/48"),
	mustCIDR("2002::/16"),
}

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// publicAddress reports whether an address is one the server may call.
func publicAddress(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	for _, n := range notPublic {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

// GetPushConfig returns the VAPID public key, or an empty key when push is off.
func (s *Service) GetPushConfig(context.Context, gen.GetPushConfigRequestObject) (gen.GetPushConfigResponseObject, error) {
	return gen.GetPushConfig200JSONResponse{PublicKey: s.public}, nil
}

// CreatePushSubscription stores the subscription of the browser. The same
// endpoint twice is one subscription.
func (s *Service) CreatePushSubscription(ctx context.Context, req gen.CreatePushSubscriptionRequestObject) (gen.CreatePushSubscriptionResponseObject, error) {
	u, ok := auth.UserFrom(ctx)
	if !ok || u.ID == uuid.Nil {
		return nil, problem.ErrInternal.WithCause(errors.New("no signed-in user on a protected route"))
	}
	row, err := sqlcgen.New(s.pool).UpsertPushSubscription(ctx, sqlcgen.UpsertPushSubscriptionParams{
		UserID: u.ID, Endpoint: req.Body.Endpoint, P256dh: req.Body.Keys.P256dh, Auth: req.Body.Keys.Auth, Locale: req.Body.Locale,
	})
	if err != nil {
		return nil, fmt.Errorf("store push subscription: %w", err)
	}
	return gen.CreatePushSubscription201JSONResponse{Id: row.ID, CreatedAt: row.CreatedAt}, nil
}

// DeletePushSubscription removes a subscription of the signed-in user.
func (s *Service) DeletePushSubscription(ctx context.Context, req gen.DeletePushSubscriptionRequestObject) (gen.DeletePushSubscriptionResponseObject, error) {
	u, ok := auth.UserFrom(ctx)
	if !ok || u.ID == uuid.Nil {
		return nil, problem.ErrInternal.WithCause(errors.New("no signed-in user on a protected route"))
	}
	n, err := sqlcgen.New(s.pool).DeletePushSubscription(ctx, sqlcgen.DeletePushSubscriptionParams{ID: req.PushSubscriptionId, UserID: u.ID})
	if err != nil {
		return nil, fmt.Errorf("delete push subscription: %w", err)
	}
	if n == 0 {
		return nil, problem.ErrNotFound
	}
	return gen.DeletePushSubscription204Response{}, nil
}

var _ engine.Notifier = (*Service)(nil)

// maxParallel bounds the pushes of one inbox item.
const maxParallel = 8

// InboxItem queues the push message of a new inbox item. It never waits for a
// push service: a worker sends the messages. A full queue drops the item and
// logs it once.
func (s *Service) InboxItem(ctx context.Context, taskID uuid.UUID) {
	if !s.Enabled() {
		return
	}
	select {
	case <-s.closed:
		return
	default:
	}
	s.startMu.Do(func() { go s.work() }) //nolint:contextcheck // The worker belongs to the service, not to the caller.
	select {
	case <-s.closed:
	case s.queue <- taskID:
	default:
		s.dropOnce.Do(func() {
			s.logger.WarnContext(ctx, "push: the queue is full, messages are dropped", "queue_size", queueSize)
		})
	}
}

// Close stops the worker after the items that wait were sent, or after the
// context ends. Nothing is queued after it.
func (s *Service) Close(ctx context.Context) {
	select {
	case <-s.closed:
		return
	default:
		close(s.closed)
	}
	s.startMu.Do(func() { close(s.done) }) // No worker ever ran.
	select {
	case <-s.done:
	case <-ctx.Done():
	}
}

func (s *Service) work() {
	defer close(s.done)
	for {
		select {
		case id := <-s.queue:
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			s.sendItem(ctx, id)
			cancel()
		case <-s.closed:
			return
		}
	}
}

// sendItem sends the push message of a task to every subscription. A
// subscription the push service reports as gone (404 or 410) is removed.
func (s *Service) sendItem(ctx context.Context, taskID uuid.UUID) {
	q := sqlcgen.New(s.pool)
	task, err := q.GetTask(ctx, taskID)
	if err != nil {
		if !db.IsNoRows(err) {
			s.logger.ErrorContext(ctx, "push: load task", "task_id", taskID, "error", err)
		}
		return
	}
	reason := gen.InboxReasonHumanStep
	switch {
	case task.State == engine.StateNeedsAttention:
		reason = gen.InboxReasonNeedsAttention
	case task.StepStatus != nil && *task.StepStatus == engine.StatusWaitingForInput:
		reason = gen.InboxReasonRunWaiting
	}
	subs, err := q.ListPushSubscriptions(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "push: list subscriptions", "error", err)
		return
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, maxParallel)
	for _, sub := range subs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			s.send(ctx, q, sub, task, reason)
		}()
	}
	wg.Wait()
}

// title cuts the title of the task to what the contract allows.
func title(t string) string {
	r := []rune(t)
	if len(r) > 200 {
		return string(r[:200])
	}
	return t
}

func (s *Service) send(ctx context.Context, q *sqlcgen.Queries, sub sqlcgen.ListPushSubscriptionsRow, task sqlcgen.Task, reason gen.InboxReason) {
	payload, err := json.Marshal(gen.PushPayload{
		TaskId: task.ID, TaskNumber: int(task.Number), Title: title(task.Title), Reason: reason, Locale: sub.Locale,
	})
	if err != nil {
		s.logger.ErrorContext(ctx, "push: encode payload", "error", err)
		return
	}
	resp, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{
		Endpoint: sub.Endpoint, Keys: webpush.Keys{Auth: sub.Auth, P256dh: sub.P256dh},
	}, &webpush.Options{
		HTTPClient: s.client, Subscriber: s.subject, VAPIDPublicKey: s.public, VAPIDPrivateKey: s.private,
		TTL: 24 * 3600, Urgency: webpush.UrgencyNormal,
	})
	if err != nil {
		// The error can name the endpoint: log the ID of the subscription only.
		s.logger.WarnContext(ctx, "push: send failed", "subscription_id", sub.ID)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		if err := q.DeletePushSubscriptionByID(ctx, sub.ID); err != nil {
			s.logger.ErrorContext(ctx, "push: remove expired subscription", "subscription_id", sub.ID, "error", err)
		}
	case resp.StatusCode >= http.StatusBadRequest:
		s.logger.WarnContext(ctx, "push: the push service refused", "subscription_id", sub.ID, "status", resp.StatusCode)
	}
}
