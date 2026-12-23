// SPDX-License-Identifier: Elastic-2.0

package notify

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/webhook"
)

// maxURL is the longest webhook URL.
const maxURL = 2000

// Handlers serve the notification settings and the webhook of the signed-in user.
type Handlers struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// NewHandlers returns the handlers of the webhook routes.
func NewHandlers(pool *pgxpool.Pool) *Handlers { return &Handlers{pool: pool, now: time.Now} }

// sessionUser returns the user of the request when it came with a session. A
// token must not redirect the notifications of its owner.
func sessionUser(ctx context.Context) (uuid.UUID, error) {
	if _, ok := auth.APITokenFrom(ctx); ok {
		return uuid.Nil, problem.ErrSessionRequired
	}
	u, ok := auth.UserFrom(ctx)
	if !ok || u.ID == uuid.Nil {
		return uuid.Nil, problem.ErrInternal.WithCause(errors.New("no signed-in user on a protected route"))
	}
	return u.ID, nil
}

// newSecret makes 32 random bytes in base64url.
func newSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("make secret: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// validateURL checks a webhook URL: https, short, and no literal address of a
// private network. A host name is checked when the server dials it.
func validateURL(raw string) *problem.Error {
	bad := func(detail string) *problem.Error {
		return problem.Invalid(problem.FieldWithDetail("url", gen.InvalidFormat, detail))
	}
	if len(raw) > maxURL {
		return problem.Invalid(problem.Field("url", gen.TooLong))
	}
	if !strings.HasPrefix(raw, "https://") {
		return bad("the URL must start with https://")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return bad("the URL is not valid")
	}
	if ip := net.ParseIP(strings.Trim(u.Hostname(), "[]")); ip != nil && !webhook.PublicAddress(ip) {
		return bad("the address is not public")
	}
	return nil
}

func (h *Handlers) load(ctx context.Context, q *sqlcgen.Queries, userID uuid.UUID) (gen.Webhook, error) {
	row, err := q.GetUserWebhook(ctx, userID)
	if db.IsNoRows(err) {
		return gen.Webhook{}, problem.ErrNotFound
	}
	if err != nil {
		return gen.Webhook{}, fmt.Errorf("load webhook: %w", err)
	}
	out := gen.Webhook{Url: row.Url, Enabled: row.Enabled, CreatedAt: row.CreatedAt}
	last, err := q.LatestWebhookDelivery(ctx, userID)
	switch {
	case db.IsNoRows(err):
	case err != nil:
		return gen.Webhook{}, fmt.Errorf("load latest delivery: %w", err)
	default:
		out.LastDelivery = &gen.WebhookDelivery{Status: gen.WebhookDeliveryStatus(last.Status), At: last.At, Error: last.LastError}
	}
	return out, nil
}

// GetMyNotifications reads how the user is notified. An absence that is over
// reads as none.
func (h *Handlers) GetMyNotifications(ctx context.Context, _ gen.GetMyNotificationsRequestObject) (gen.GetMyNotificationsResponseObject, error) {
	id, err := sessionUser(ctx)
	if err != nil {
		return nil, err
	}
	row, err := sqlcgen.New(h.pool).GetNotificationPreferences(ctx, id)
	if err != nil {
		return nil, wrap(err)
	}
	out := gen.NotificationPreferences{IncludeOrchestrator: row.NotifyOrchestrator}
	if row.QuietFrom != nil && row.QuietTo != nil && row.QuietTimeZone != nil {
		out.QuietHours = &gen.QuietHours{From: clockTime(*row.QuietFrom), To: clockTime(*row.QuietTo), TimeZone: *row.QuietTimeZone}
	}
	if row.AwayUntil != nil && row.AwayUntil.After(h.now()) {
		out.AwayUntil = row.AwayUntil
	}
	return gen.GetMyNotifications200JSONResponse(out), nil
}

// PutMyNotifications replaces how the user is notified.
func (h *Handlers) PutMyNotifications(ctx context.Context, req gen.PutMyNotificationsRequestObject) (gen.PutMyNotificationsResponseObject, error) {
	id, err := sessionUser(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, problem.Invalid(problem.Field("include_orchestrator", gen.Required))
	}
	p := sqlcgen.SetNotificationPreferencesParams{ID: id, NotifyOrchestrator: req.Body.IncludeOrchestrator}
	var fields []gen.FieldError
	if hours := req.Body.QuietHours; hours != nil {
		from, fromOK := minuteOfDay(hours.From)
		if !fromOK {
			fields = append(fields, problem.FieldWithDetail("quiet_hours.from", gen.InvalidFormat, "the time must be HH:MM"))
		}
		to, toOK := minuteOfDay(hours.To)
		if !toOK {
			fields = append(fields, problem.FieldWithDetail("quiet_hours.to", gen.InvalidFormat, "the time must be HH:MM"))
		} else if fromOK && from == to {
			fields = append(fields, problem.FieldWithDetail("quiet_hours.to", gen.InvalidFormat, "the end must differ from the start"))
		}
		// "Local" is the zone of the server, which is none of the person.
		if _, err := time.LoadLocation(hours.TimeZone); err != nil || hours.TimeZone == "" || hours.TimeZone == "Local" {
			fields = append(fields, problem.FieldWithDetail("quiet_hours.time_zone", gen.InvalidFormat, "unknown time zone"))
		}
		p.QuietFrom, p.QuietTo, p.QuietTimeZone = &from, &to, &hours.TimeZone
	}
	if until := req.Body.AwayUntil; until != nil {
		if !until.After(h.now()) {
			fields = append(fields, problem.FieldWithDetail("away_until", gen.InvalidFormat, "the time must be in the future"))
		}
		p.AwayUntil = until
	}
	if len(fields) > 0 {
		return nil, problem.Invalid(fields...)
	}
	if err := sqlcgen.New(h.pool).SetNotificationPreferences(ctx, p); err != nil {
		return nil, wrap(err)
	}
	return gen.PutMyNotifications204Response{}, nil
}

// minuteOfDay reads a time written as HH:MM.
func minuteOfDay(value string) (int16, bool) {
	t, err := time.Parse("15:04", value)
	if err != nil || len(value) != len("15:04") {
		return 0, false
	}
	return int16(t.Hour()*60 + t.Minute()), true //nolint:gosec // At most 1439.
}

// clockTime writes a minute of the day as HH:MM.
func clockTime(minute int16) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }

// GetMyWebhook returns the webhook of the user, without its secret.
func (h *Handlers) GetMyWebhook(ctx context.Context, _ gen.GetMyWebhookRequestObject) (gen.GetMyWebhookResponseObject, error) {
	id, err := sessionUser(ctx)
	if err != nil {
		return nil, err
	}
	w, err := h.load(ctx, sqlcgen.New(h.pool), id)
	if err != nil {
		return nil, wrap(err)
	}
	return gen.GetMyWebhook200JSONResponse(w), nil
}

// PutMyWebhook creates or changes the webhook of the user.
func (h *Handlers) PutMyWebhook(ctx context.Context, req gen.PutMyWebhookRequestObject) (gen.PutMyWebhookResponseObject, error) {
	id, err := sessionUser(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, problem.Invalid(problem.Field("url", gen.Required))
	}
	if perr := validateURL(req.Body.Url); perr != nil {
		return nil, perr
	}
	secret, err := newSecret()
	if err != nil {
		return nil, problem.ErrInternal.WithCause(err)
	}
	q := sqlcgen.New(h.pool)
	created, err := q.InsertUserWebhook(ctx, sqlcgen.InsertUserWebhookParams{UserID: id, Url: req.Body.Url, Secret: secret, Enabled: req.Body.Enabled})
	if err != nil {
		return nil, problem.ErrInternal.WithCause(fmt.Errorf("insert webhook: %w", err))
	}
	out := gen.WebhookSaved{}
	if created == 1 {
		out.Secret = &secret
	} else if n, err := q.UpdateUserWebhook(ctx, sqlcgen.UpdateUserWebhookParams{UserID: id, Url: req.Body.Url, Enabled: req.Body.Enabled}); err != nil {
		return nil, problem.ErrInternal.WithCause(fmt.Errorf("update webhook: %w", err))
	} else if n == 0 {
		return nil, problem.ErrConflict // Deleted between the two statements.
	}
	w, err := h.load(ctx, q, id)
	if err != nil {
		return nil, wrap(err)
	}
	out.Url, out.Enabled, out.CreatedAt, out.LastDelivery = w.Url, w.Enabled, w.CreatedAt, w.LastDelivery
	return gen.PutMyWebhook200JSONResponse(out), nil
}

// RotateMyWebhookSecret replaces the secret and returns the new one.
func (h *Handlers) RotateMyWebhookSecret(ctx context.Context, _ gen.RotateMyWebhookSecretRequestObject) (gen.RotateMyWebhookSecretResponseObject, error) {
	id, err := sessionUser(ctx)
	if err != nil {
		return nil, err
	}
	secret, err := newSecret()
	if err != nil {
		return nil, problem.ErrInternal.WithCause(err)
	}
	n, err := sqlcgen.New(h.pool).RotateUserWebhookSecret(ctx, sqlcgen.RotateUserWebhookSecretParams{UserID: id, Secret: secret})
	if err != nil {
		return nil, problem.ErrInternal.WithCause(fmt.Errorf("rotate secret: %w", err))
	}
	if n == 0 {
		return nil, problem.ErrNotFound
	}
	return gen.RotateMyWebhookSecret200JSONResponse{Secret: secret}, nil
}

// DeleteMyWebhook deletes the webhook of the user.
func (h *Handlers) DeleteMyWebhook(ctx context.Context, _ gen.DeleteMyWebhookRequestObject) (gen.DeleteMyWebhookResponseObject, error) {
	id, err := sessionUser(ctx)
	if err != nil {
		return nil, err
	}
	n, err := sqlcgen.New(h.pool).DeleteUserWebhook(ctx, id)
	if err != nil {
		return nil, problem.ErrInternal.WithCause(fmt.Errorf("delete webhook: %w", err))
	}
	if n == 0 {
		return nil, problem.ErrNotFound
	}
	return gen.DeleteMyWebhook204Response{}, nil
}

// wrap turns an error of the store into a problem.
func wrap(err error) error {
	var p *problem.Error
	if errors.As(err, &p) {
		return err
	}
	return problem.ErrInternal.WithCause(err)
}
