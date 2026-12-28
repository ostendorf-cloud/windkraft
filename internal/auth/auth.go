// SPDX-License-Identifier: Elastic-2.0

// Package auth signs a person in with GitHub and keeps the web session.
//
// The package writes no log line about a sign-in: it returns what happened and
// the caller logs it with the request in hand. No error of this package holds the
// client secret, a code, an access token or a session token.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/config"
)

const (
	// loginAttemptTTL is how long a started sign-in may take.
	loginAttemptTTL = 10 * time.Minute
	// touchInterval is the shortest time between two updates of last_seen_at.
	touchInterval = time.Minute
	// tokenBytes is the size of a session token, a state and a code verifier.
	tokenBytes = 32
	// httpTimeout bounds every call to GitHub.
	httpTimeout = 10 * time.Second
)

// Error codes the sign-in redirects with. They are codes of the contract.
const (
	CodeLoginNotAllowed = "login_not_allowed"
	CodeUnauthenticated = "unauthenticated"
	CodeInternal        = "internal"
)

// ErrUnauthenticated says there is no valid session.
var ErrUnauthenticated = errors.New("no valid session")

// User is a person who signed in.
type User struct {
	ID        uuid.UUID
	GitHubID  int64
	Login     string
	Name      *string
	AvatarURL string
}

// DB is what the package needs from the database. *pgxpool.Pool fits.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Options are the inputs of a Service.
type Options struct {
	// Config holds the settings of the sign-in.
	Config config.Auth
	// Origin is the first allowed origin of the web app. Every redirect after
	// the sign-in goes there.
	Origin string
	DB     DB
	// HTTPClient calls GitHub. The default has a timeout of 10 seconds.
	HTTPClient *http.Client
	// Now returns the time. The default is time.Now.
	Now func() time.Time
	// NewID makes a UUIDv7. The default reads the system clock and randomness.
	NewID func() (uuid.UUID, error)
	// Logger receives the few warnings of the package: a failed update of the
	// last use of a session and a failed clean-up. The default discards them.
	Logger *slog.Logger
	// Random is the source of tokens. The default is crypto/rand.
	Random io.Reader
}

// Service holds the sign-in and the sessions.
type Service struct {
	cfg    config.Auth
	origin string
	db     DB
	http   *http.Client
	now    func() time.Time
	newID  func() (uuid.UUID, error)
	random io.Reader
	log    *slog.Logger
}

// New builds a Service.
func New(o Options) (*Service, error) {
	if o.DB == nil {
		return nil, errors.New("auth: a database is required")
	}
	if o.Origin == "" {
		return nil, errors.New("auth: the origin of the web app is required")
	}
	s := &Service{
		cfg: o.Config, origin: o.Origin, db: o.DB, http: o.HTTPClient,
		now: o.Now, newID: o.NewID, random: o.Random, log: o.Logger,
	}
	if s.http == nil {
		s.http = &http.Client{
			Timeout: httpTimeout,
			// A redirect from GitHub would carry the client secret to another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	if s.now == nil {
		s.now = func() time.Time { return time.Now().UTC() }
	}
	if s.newID == nil {
		s.newID = uuid.NewV7
	}
	if s.random == nil {
		s.random = rand.Reader
	}
	return s, nil
}

// Config returns the settings the service runs with.
func (s *Service) Config() config.Auth { return s.cfg }

// randomToken returns 32 random bytes as unpadded base64url.
func (s *Service) randomToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := io.ReadFull(s.random, b); err != nil {
		return "", fmt.Errorf("read randomness: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// hashToken returns the SHA-256 of a token. A token holds 256 bits of
// randomness, so a fast hash is enough.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// equal compares two secrets in constant time.
func equal(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }

type ctxKey int

const (
	keyUser ctxKey = iota
	keySession
	keyRun
	keyAPIToken
	keyOrchestrator
	keySignInGone
	keyReporter
)

// WithSignInGone returns a context that carries the check whether the sign-in
// of the request ended since the request arrived. A connection that stays open
// asks it now and then.
func WithSignInGone(ctx context.Context, gone func(context.Context) bool) context.Context {
	return context.WithValue(ctx, keySignInGone, gone)
}

// SignInGone reports whether the sign-in of the request ended. A context
// without a check reports true, so a route that is mounted without the sign-in
// fails closed.
func SignInGone(ctx context.Context) bool {
	gone, ok := ctx.Value(keySignInGone).(func(context.Context) bool)
	return !ok || gone(ctx)
}

// WithUser returns a context that carries the signed-in user.
func WithUser(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, keyUser, u)
}

// UserFrom returns the signed-in user of the request.
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(keyUser).(User)
	return u, ok
}

// WithSessionID returns a context that carries the ID of the session.
func WithSessionID(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, keySession, id)
}

// SessionIDFrom returns the ID of the session of the request.
func SessionIDFrom(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(keySession).(uuid.UUID)
	return id, ok
}

// WithUsageReporter marks a request made with the token of a computer that
// reports usage.
func WithUsageReporter(ctx context.Context, r UsageReporter) context.Context {
	return context.WithValue(ctx, keyReporter, r)
}

// UsageReporterFrom returns the computer whose token the request came with.
func UsageReporterFrom(ctx context.Context) (UsageReporter, bool) {
	r, ok := ctx.Value(keyReporter).(UsageReporter)
	return r, ok
}

// WithRunID returns a context that carries the ID of the agent run whose read
// token made the request. Such a request has no user.
func WithRunID(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, keyRun, id)
}

// WithOrchestrator marks a request made with the token of the orchestrator.
// Such a request has no user.
func WithOrchestrator(ctx context.Context) context.Context {
	return context.WithValue(ctx, keyOrchestrator, true)
}

// IsOrchestrator reports whether the token of the orchestrator made the request.
func IsOrchestrator(ctx context.Context) bool {
	v, _ := ctx.Value(keyOrchestrator).(bool)
	return v
}

// RunIDFrom returns the ID of the run whose read token made the request.
func RunIDFrom(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(keyRun).(uuid.UUID)
	return id, ok
}

// WithAPIToken returns a context that carries the API token the
// request came with. A request with a session has none.
func WithAPIToken(ctx context.Context, t APIToken) context.Context {
	return context.WithValue(ctx, keyAPIToken, t)
}

// APITokenFrom returns the ID of the API token the request came with, and
// whether it came with one.
func APITokenFrom(ctx context.Context) (uuid.UUID, bool) {
	t, ok := ctx.Value(keyAPIToken).(APIToken)
	return t.ID, ok
}

// APITokenAccess returns the personal token access, or empty for other callers.
func APITokenAccess(ctx context.Context) gen.ApiTokenAccess {
	t, _ := ctx.Value(keyAPIToken).(APIToken)
	return t.Access
}
