// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

const (
	// MaxAPITokens is how many API tokens one person holds.
	MaxAPITokens = 50
	// MaxAPITokenNameLength is the longest name of an API token, in characters.
	MaxAPITokenNameLength = 100
)

// Errors of the API tokens. The caller turns them into answers.
var (
	// ErrTokenAccess indicates an unknown kind of token.
	ErrTokenAccess = errors.New("unknown API token access")
	// ErrTokenLimit says the person holds MaxAPITokens tokens already.
	ErrTokenLimit = errors.New("the limit of API tokens is reached")
	// ErrTokenName says the name is empty or too long.
	ErrTokenName = errors.New("the name of an API token has 1 to 100 characters")
	// ErrTokenExpiry says the lifetime is not one the service offers.
	ErrTokenExpiry = errors.New("the lifetime of an API token is 30, 90 or 365 days, or none")
	// ErrTokenNotFound says the person holds no token with this ID.
	ErrTokenNotFound = errors.New("no such API token")
)

// APIToken is a personal API token without the secret.
type APIToken struct {
	Access     gen.ApiTokenAccess
	ID         uuid.UUID
	Name       string
	ExpiresAt  *time.Time
	LastUsedAt *time.Time
	CreatedAt  time.Time
}

func apiTokenOf(id uuid.UUID, name, access string, expires, lastUsed *time.Time, created time.Time) APIToken {
	return APIToken{ID: id, Access: gen.ApiTokenAccess(access), Name: name, ExpiresAt: expires, LastUsedAt: lastUsed, CreatedAt: created}
}

// CreateAPIToken makes a token for the user. expiresInDays is 30, 90 or 365,
// or nil for a token that does not expire. It returns the token, which is
// never readable again, and the stored row. It returns ErrTokenLimit when the
// user holds MaxAPITokens tokens.
func (s *Service) CreateAPIToken(ctx context.Context, user User, name string, expiresInDays *int, access gen.ApiTokenAccess) (string, APIToken, error) {
	if !access.Valid() {
		return "", APIToken{}, ErrTokenAccess
	}
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > MaxAPITokenNameLength {
		return "", APIToken{}, ErrTokenName
	}
	now := s.now()
	var expires *time.Time
	if expiresInDays != nil {
		switch *expiresInDays {
		case 30, 90, 365:
			t := now.AddDate(0, 0, *expiresInDays)
			expires = &t
		default:
			return "", APIToken{}, ErrTokenExpiry
		}
	}
	tok, hash, err := token.NewWithPrefix(s.random, token.PersonalPrefix)
	if err != nil {
		return "", APIToken{}, fmt.Errorf("make a token: %w", err)
	}
	id, err := s.newID()
	if err != nil {
		return "", APIToken{}, fmt.Errorf("make an ID: %w", err)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", APIToken{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	// The lock on the user serializes the count and the insert, so two
	// requests at once cannot pass the limit.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, user.ID); err != nil {
		return "", APIToken{}, fmt.Errorf("lock the user: %w", err)
	}
	q := sqlcgen.New(tx)
	n, err := q.CountAPITokens(ctx, user.ID)
	if err != nil {
		return "", APIToken{}, fmt.Errorf("count the API tokens: %w", err)
	}
	if n >= MaxAPITokens {
		return "", APIToken{}, ErrTokenLimit
	}
	row, err := q.InsertAPIToken(ctx, sqlcgen.InsertAPITokenParams{
		ID: id, UserID: user.ID, Name: name, Access: string(access), TokenHash: hash, ExpiresAt: expires, CreatedAt: now,
	})
	if err != nil {
		return "", APIToken{}, fmt.Errorf("store the API token: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", APIToken{}, fmt.Errorf("commit: %w", err)
	}
	return tok, apiTokenOf(row.ID, row.Name, row.Access, row.ExpiresAt, row.LastUsedAt, row.CreatedAt), nil
}

// ListAPITokens returns the tokens of the user, newest first.
func (s *Service) ListAPITokens(ctx context.Context, user User) ([]APIToken, error) {
	rows, err := sqlcgen.New(s.db).ListAPITokens(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("list the API tokens: %w", err)
	}
	out := make([]APIToken, 0, len(rows))
	for _, r := range rows {
		out = append(out, apiTokenOf(r.ID, r.Name, r.Access, r.ExpiresAt, r.LastUsedAt, r.CreatedAt))
	}
	return out, nil
}

// DeleteAPIToken revokes a token of the user. It returns ErrTokenNotFound when
// the user holds no token with this ID.
func (s *Service) DeleteAPIToken(ctx context.Context, user User, id uuid.UUID) error {
	n, err := sqlcgen.New(s.db).DeleteAPIToken(ctx, sqlcgen.DeleteAPITokenParams{ID: id, UserID: user.ID})
	if err != nil {
		return fmt.Errorf("delete the API token: %w", err)
	}
	if n == 0 {
		return ErrTokenNotFound
	}
	return nil
}

// IsAPIToken reports whether a bearer value is meant as a personal API token.
func IsAPIToken(value string) bool { return strings.HasPrefix(value, token.PersonalPrefix) }

// AuthenticateToken finds the user of a personal API token. It returns
// ErrUnauthenticated when the value has not the shape of a token, when the
// token is unknown or expired, or when the owner is no longer on the list of
// allowed logins. The time of the last use is updated at most once a minute.
func (s *Service) AuthenticateToken(ctx context.Context, value string) (User, APIToken, error) {
	row, err := s.findToken(ctx, value)
	if err != nil {
		return User{}, APIToken{}, err
	}
	now := s.now()
	if row.LastUsedAt == nil || now.Sub(*row.LastUsedAt) >= touchInterval {
		// The token is valid either way: a failed update must not refuse the request.
		if err := sqlcgen.New(s.db).TouchAPIToken(ctx, sqlcgen.TouchAPITokenParams{ID: row.ID, Now: &now}); err != nil {
			s.log.WarnContext(ctx, "update of the last use of an API token failed", "error", err)
		}
	}
	return User{ID: row.UserID, GitHubID: row.GithubID, Login: row.GithubLogin, Name: row.UserName, AvatarURL: row.AvatarUrl}, apiTokenOf(row.ID, row.Name, row.Access, row.ExpiresAt, row.LastUsedAt, row.CreatedAt), nil
}

// CheckToken is AuthenticateToken without the use: it leaves the time of the
// last use as it is. An open connection asks with it whether its token still
// holds.
func (s *Service) CheckToken(ctx context.Context, value string) error {
	_, err := s.findToken(ctx, value)
	return err
}

// findToken returns the valid API token of a value with its owner, or
// ErrUnauthenticated.
func (s *Service) findToken(ctx context.Context, value string) (sqlcgen.GetAPITokenByHashRow, error) {
	var none sqlcgen.GetAPITokenByHashRow
	if !token.Shape(value, token.PersonalPrefix) {
		return none, ErrUnauthenticated
	}
	hash := hashToken(value)
	row, err := sqlcgen.New(s.db).GetAPITokenByHash(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, ErrUnauthenticated
	}
	if err != nil {
		return none, fmt.Errorf("find the API token: %w", err)
	}
	// The lookup went by the hash already. The comparison keeps the check of
	// the secret in one place that does not depend on the database.
	if !equal(row.TokenHash, hash) {
		return none, ErrUnauthenticated
	}
	if row.ExpiresAt != nil && !s.now().Before(*row.ExpiresAt) {
		return none, ErrUnauthenticated
	}
	if !s.cfg.Allowed(row.GithubID, row.GithubLogin) {
		return none, ErrUnauthenticated
	}
	return row, nil
}
