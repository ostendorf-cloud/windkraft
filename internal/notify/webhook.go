// SPDX-License-Identifier: Elastic-2.0

package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/webhook"
)

// DeliveryHeader carries the ID of the delivery. It is the same for every try
// of one delivery, so a receiver can drop a repeat.
const DeliveryHeader = "X-Windkraft-Delivery"

// Webhook is the channel that posts a signed JSON body to the webhook of a user.
type Webhook struct {
	pool   *pgxpool.Pool
	client *http.Client
	logger *slog.Logger
}

var _ Channel = (*Webhook)(nil)

// NewWebhook returns the channel. A nil client is the client of
// webhook.SafeClient: it refuses private addresses and follows no redirect.
func NewWebhook(pool *pgxpool.Pool, client *http.Client, logger *slog.Logger) *Webhook {
	if client == nil {
		client = webhook.SafeClient()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Webhook{pool: pool, client: client, logger: logger}
}

// Send posts the notification to the URL of the user.
func (w *Webhook) Send(ctx context.Context, d Delivery, m Message) Result {
	hook, err := sqlcgen.New(w.pool).GetUserWebhook(ctx, d.UserID)
	if db.IsNoRows(err) || (err == nil && !hook.Enabled) {
		return Result{Gone: true}
	}
	if err != nil {
		w.logger.ErrorContext(ctx, "webhook: load the webhook", "user_id", d.UserID, "error", err)
		return Result{Retry: true, Detail: "database error"}
	}
	body, err := Body(d.NotificationID.String(), m.Notification)
	if err != nil {
		return Result{Detail: "encode the body"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.Url, bytes.NewReader(body))
	if err != nil {
		return Result{Detail: "build the request"} // The error can quote the URL.
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "windkraft-notify")
	req.Header.Set(DeliveryHeader, d.ID.String())
	req.Header.Set(webhook.SignatureHeader, webhook.Sign([]byte(hook.Secret), body))

	host := hostOf(hook.Url)
	resp, err := w.client.Do(req)
	if err != nil {
		// The error of the client quotes the URL: keep only that it failed.
		w.logger.WarnContext(ctx, "webhook: the request failed", "user_id", d.UserID, "host", host)
		return Result{Retry: true, Detail: "the request failed"}
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	detail := fmt.Sprintf("status %d", resp.StatusCode)
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return Result{OK: true}
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		w.logger.WarnContext(ctx, "webhook: the receiver failed", "user_id", d.UserID, "host", host, "status", resp.StatusCode)
		return Result{Retry: true, Detail: detail}
	default:
		w.logger.WarnContext(ctx, "webhook: the receiver refused", "user_id", d.UserID, "host", host, "status", resp.StatusCode)
		return Result{Detail: detail}
	}
}

// Body is the JSON body of a notification, as documented in the schema
// NotificationWebhookPayload.
func Body(notificationID string, n engine.Notification) ([]byte, error) {
	type taskRef struct {
		ID        string `json:"id"`
		Number    int64  `json:"number"`
		ProjectID string `json:"project_id"`
		Title     string `json:"title"`
	}
	type payload struct {
		ID           string                        `json:"id"`
		Event        string                        `json:"event"`
		Reason       *string                       `json:"reason"`
		Level        *engine.Level                 `json:"level"`
		Task         *taskRef                      `json:"task"`
		Secret       *gen.NotificationSecret       `json:"secret"`
		Orchestrator *gen.NotificationOrchestrator `json:"orchestrator"`
		OccurredAt   string                        `json:"occurred_at"`
	}
	p := payload{
		ID: notificationID, Event: "task." + string(n.Kind),
		Secret:       Secret(n),
		Orchestrator: Orchestrator(n),
		OccurredAt:   n.OccurredAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00"),
	}
	if n.Reason != "" {
		p.Reason = &n.Reason
	}
	if n.Level != "" {
		p.Level = &n.Level
	}
	if n.TaskID != uuid.Nil {
		p.Task = &taskRef{ID: n.TaskID.String(), Number: n.TaskNumber, ProjectID: n.ProjectID.String(), Title: n.Title}
	}
	return json.Marshal(p)
}

// Orchestrator is the field `orchestrator` of both payloads: null unless the
// orchestrator does not react.
func Orchestrator(n engine.Notification) *gen.NotificationOrchestrator {
	o := n.Orchestrator
	if o == nil {
		return nil
	}
	out := &gen.NotificationOrchestrator{Cause: o.Cause, Since: o.Since, Moved: o.Moved, HeldTotal: o.HeldTotal}
	raw, err := json.Marshal(o.Held)
	if err == nil {
		_ = json.Unmarshal(raw, &out.Held)
	}
	return out
}

// Secret is the field `secret` of both payloads: null unless a secret was caught.
func Secret(n engine.Notification) *gen.NotificationSecret {
	if n.Secret == nil {
		return nil
	}
	return &gen.NotificationSecret{Source: gen.SecretSource(n.Secret.Source), Name: n.Secret.Name, Runner: n.Secret.Runner}
}

// hostOf returns the host of a URL, for the log. It is empty when the URL does not parse.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}
