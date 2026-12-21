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

// Handlers serve the webhook of the signed-in user.
type Handlers struct {
	pool *pgxpool.Pool
}

// NewHandlers returns the handlers of the webhook routes.
func NewHandlers(pool *pgxpool.Pool) *Handlers { return &Handlers{pool: pool} }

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

// GetMyNotifications reads the preference for both delivery channels.
func (h *Handlers) GetMyNotifications(ctx context.Context, _ gen.GetMyNotificationsRequestObject) (gen.GetMyNotificationsResponseObject, error) {
	id, err := sessionUser(ctx)
	if err != nil {
		return nil, err
	}
	include, err := sqlcgen.New(h.pool).GetNotifyOperator(ctx, id)
	if err != nil {
		return nil, wrap(err)
	}
	return gen.GetMyNotifications200JSONResponse{IncludeOperator: include}, nil
}

// PutMyNotifications sets the preference for both delivery channels.
func (h *Handlers) PutMyNotifications(ctx context.Context, req gen.PutMyNotificationsRequestObject) (gen.PutMyNotificationsResponseObject, error) {
	id, err := sessionUser(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, problem.Invalid(problem.Field("include_operator", gen.Required))
	}
	if err := sqlcgen.New(h.pool).SetNotifyOperator(ctx, sqlcgen.SetNotifyOperatorParams{ID: id, NotifyOperator: req.Body.IncludeOperator}); err != nil {
		return nil, wrap(err)
	}
	return gen.PutMyNotifications204Response{}, nil
}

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
