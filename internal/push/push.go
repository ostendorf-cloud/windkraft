// SPDX-License-Identifier: Elastic-2.0

// Package push serves the subscription endpoints of web push and sends a
// notification to one subscription as a channel of the notify package. Push is
// off when no VAPID key pair is configured.
package push

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/webhook"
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
}

// New returns a service. A service without keys is off: it sends nothing and
// answers the config endpoint with an empty key.
func New(o Options) *Service {
	s := &Service{
		pool: o.Pool, public: o.PublicKey, private: o.PrivateKey, subject: o.Subject, logger: o.Logger, client: o.Client,
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.client == nil {
		s.client = webhook.SafeClient()
	}
	return s
}

// Enabled reports whether push is on.
func (s *Service) Enabled() bool { return s.public != "" && s.private != "" }

// GetPushConfig returns the VAPID public key, or an empty key when push is off.
func (s *Service) GetPushConfig(context.Context, gen.GetPushConfigRequestObject) (gen.GetPushConfigResponseObject, error) {
	return gen.GetPushConfig200JSONResponse{PublicKey: s.public}, nil
}

// CreatePushSubscription stores the subscription of the browser. The same
// endpoint twice is one subscription.
func (s *Service) CreatePushSubscription(ctx context.Context, req gen.CreatePushSubscriptionRequestObject) (gen.CreatePushSubscriptionResponseObject, error) {
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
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
	u, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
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

var _ notify.Channel = (*Service)(nil)

// title cuts the title of the task to what the contract allows.
func title(t string) string {
	r := []rune(t)
	if len(r) > 200 {
		return string(r[:200])
	}
	return t
}

// payloadOf is the body of a push. A message about a runner has no task: its
// title is the name of the runner. A push for several notifications names one
// of them and leads to none.
func payloadOf(m notify.Message, locale string) gen.PushPayload {
	n := m.Notification
	p := gen.PushPayload{Title: title(n.Title), Reason: reasonOf(n), Locale: locale, Secret: notify.Secret(n), Orchestrator: notify.Orchestrator(n)}
	// The titles of held items would not fit into a push. The push names their
	// numbers, the webhook carries the titles.
	if o := p.Orchestrator; o != nil {
		for i := range o.Held {
			o.Held[i].Title = ""
		}
	}
	if n.Level != "" {
		level := gen.NotificationLevel(n.Level)
		p.Level = &level
	}
	switch {
	case m.Count > 1:
		p.Reason, p.Count, p.Secret, p.Orchestrator = gen.NotificationReasonGrouped, &m.Count, nil, nil
	case n.Kind == engine.NotifyRunnerNotReady:
		cause := gen.RunnerNotReadyCause(n.Reason)
		p.RunnerId, p.Cause = &n.RunnerID, &cause
	case n.Kind == engine.NotifyRunnerDisconnected:
		p.RunnerId, p.Since = &n.RunnerID, n.Since
	case n.Kind == engine.NotifyRental:
		notice := gen.RentalNotice(n.Reason)
		p.Rental = &notice
	case n.TaskID != uuid.Nil:
		number := int(n.TaskNumber)
		p.TaskId, p.TaskNumber = &n.TaskID, &number
	}
	return p
}

// reasonOf is the reason the service worker builds the text from.
func reasonOf(n engine.Notification) gen.NotificationReason {
	switch {
	case n.Kind == engine.NotifyRunnerNotReady:
		return gen.NotificationReasonRunnerNotReady
	case n.Kind == engine.NotifyRunnerDisconnected:
		return gen.NotificationReasonRunnerDisconnected
	case n.Kind == engine.NotifyDone:
		return gen.NotificationReasonDone
	case n.Kind == engine.NotifyUsageReview:
		return gen.NotificationReasonUsageReview
	case n.Kind == engine.NotifyRental:
		return gen.NotificationReasonRental
	case n.Reason == engine.ReasonDefaultBranchRed:
		return gen.NotificationReasonDefaultBranchRed
	case n.Reason == engine.ReasonSecretCaught:
		return gen.NotificationReasonSecretCaught
	case n.Reason == engine.ReasonOrchestratorNotReacting:
		return gen.NotificationReasonOrchestratorNotReacting
	case n.Reason == engine.ReasonProposal:
		return gen.NotificationReasonProposal
	case n.Reason == engine.ReasonNeedsAttention:
		return gen.NotificationReasonNeedsAttention
	default:
		return gen.NotificationReasonHumanStep
	}
}

// Send pushes a notification to the subscription of a delivery. A
// subscription the push service reports as gone (404 or 410) is removed.
func (s *Service) Send(ctx context.Context, d notify.Delivery, m notify.Message) notify.Result {
	if !s.Enabled() {
		return notify.Result{Gone: true, Detail: "push is off"}
	}
	q := sqlcgen.New(s.pool)
	if d.PushSubscriptionID == nil {
		return notify.Result{Gone: true}
	}
	sub, err := q.GetPushSubscription(ctx, *d.PushSubscriptionID)
	if db.IsNoRows(err) {
		return notify.Result{Gone: true}
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "push: load subscription", "subscription_id", *d.PushSubscriptionID, "error", err)
		return notify.Result{Retry: true, Detail: "database error"}
	}
	payload, err := json.Marshal(payloadOf(m, sub.Locale))
	if err != nil {
		return notify.Result{Detail: "encode the payload"}
	}
	urgency := webpush.UrgencyNormal
	if m.Level == engine.LevelUrgent {
		urgency = webpush.UrgencyHigh
	}
	resp, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{
		Endpoint: sub.Endpoint, Keys: webpush.Keys{Auth: sub.Auth, P256dh: sub.P256dh},
	}, &webpush.Options{
		// The library puts mailto: before every subscriber that is not an https: address.
		HTTPClient: s.client, Subscriber: strings.TrimPrefix(s.subject, "mailto:"), VAPIDPublicKey: s.public, VAPIDPrivateKey: s.private,
		TTL: 24 * 3600, Urgency: urgency,
	})
	if err != nil {
		// The error can name the endpoint: log the ID of the subscription only.
		s.logger.WarnContext(ctx, "push: send failed", "subscription_id", sub.ID)
		return notify.Result{Retry: true, Detail: "the request failed"}
	}
	defer func() { _ = resp.Body.Close() }()
	detail := fmt.Sprintf("status %d", resp.StatusCode)
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return notify.Result{OK: true}
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		if err := q.DeletePushSubscriptionByID(ctx, sub.ID); err != nil {
			s.logger.ErrorContext(ctx, "push: remove expired subscription", "subscription_id", sub.ID, "error", err)
		}
		return notify.Result{Gone: true, Detail: detail}
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return notify.Result{Retry: true, Detail: detail}
	default:
		s.logger.WarnContext(ctx, "push: the push service refused", "subscription_id", sub.ID, "status", resp.StatusCode)
		return notify.Result{Detail: detail}
	}
}
