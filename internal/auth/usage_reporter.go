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

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

const (
	// MaxUsageReporters is how many computers one person sets up to report usage.
	MaxUsageReporters = 50
	// MaxUsageReporterNameLength is the longest name of such a computer, in
	// characters.
	MaxUsageReporterNameLength = 100
)

// Errors of the computers that report usage. The caller turns them into answers.
var (
	ErrReporterLimit    = errors.New("the limit of computers that report usage is reached")
	ErrReporterName     = errors.New("the name of a computer has 1 to 100 characters")
	ErrReporterAccount  = errors.New("no such provider account")
	ErrReporterNotFound = errors.New("no such computer")
)

// UsageReporter is a computer that reports the usage of the sessions outside
// windkraft, without its token.
type UsageReporter struct {
	ID           uuid.UUID
	Name         string
	Account      string
	AgentType    string
	LastReportAt *time.Time
	CreatedAt    time.Time
}

// CreateUsageReporter makes a token that reports usage under the name and the
// account. It returns the token, which is never readable again.
func (s *Service) CreateUsageReporter(ctx context.Context, user User, name, account string) (string, UsageReporter, error) {
	var none UsageReporter
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > MaxUsageReporterNameLength || strings.ContainsRune(name, 0) {
		return "", none, ErrReporterName
	}
	tok, hash, err := token.NewWithPrefix(s.random, token.ReporterPrefix)
	if err != nil {
		return "", none, fmt.Errorf("make a token: %w", err)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", none, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := sqlcgen.New(tx)
	// A rename of an account waits, or waits for this computer.
	if err := q.LockProviderAccounts(ctx); err != nil {
		return "", none, fmt.Errorf("lock the provider accounts: %w", err)
	}
	if _, err := q.GetProviderAccount(ctx, account); errors.Is(err, pgx.ErrNoRows) {
		return "", none, ErrReporterAccount
	} else if err != nil {
		return "", none, fmt.Errorf("get the provider account: %w", err)
	}
	// The lock on the user serializes the count and the insert.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, user.ID); err != nil {
		return "", none, fmt.Errorf("lock the user: %w", err)
	}
	n, err := q.CountUsageReporters(ctx, user.ID)
	if err != nil {
		return "", none, fmt.Errorf("count the computers: %w", err)
	}
	if n >= MaxUsageReporters {
		return "", none, ErrReporterLimit
	}
	row, err := q.InsertUsageReporter(ctx, sqlcgen.InsertUsageReporterParams{
		UserID: user.ID, Name: name, Account: account, TokenHash: hash, CreatedAt: s.now(),
	})
	if err != nil {
		return "", none, fmt.Errorf("store the computer: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", none, fmt.Errorf("commit: %w", err)
	}
	return tok, UsageReporter(row), nil
}

// ListUsageReporters returns the computers of the user that are not revoked,
// newest first.
func (s *Service) ListUsageReporters(ctx context.Context, user User) ([]UsageReporter, error) {
	rows, err := sqlcgen.New(s.db).ListUsageReporters(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("list the computers: %w", err)
	}
	out := make([]UsageReporter, 0, len(rows))
	for _, r := range rows {
		out = append(out, UsageReporter(r))
	}
	return out, nil
}

// RevokeUsageReporter ends the token of a computer of the user. What it
// reported stays. It returns ErrReporterNotFound for any other ID.
func (s *Service) RevokeUsageReporter(ctx context.Context, user User, id uuid.UUID) error {
	n, err := sqlcgen.New(s.db).RevokeUsageReporter(ctx, sqlcgen.RevokeUsageReporterParams{ID: id, UserID: user.ID, Now: s.now()})
	if err != nil {
		return fmt.Errorf("revoke the computer: %w", err)
	}
	if n == 0 {
		return ErrReporterNotFound
	}
	return nil
}

// AuthenticateUsageReporter finds the computer of a token. It returns
// ErrUnauthenticated when the value has not the shape of a token, when the token
// is unknown or revoked, or when its owner is no longer on the list of allowed
// logins.
func (s *Service) AuthenticateUsageReporter(ctx context.Context, value string) (UsageReporter, error) {
	var none UsageReporter
	if !token.Shape(value, token.ReporterPrefix) {
		return none, ErrUnauthenticated
	}
	hash := token.Hash(value)
	row, err := sqlcgen.New(s.db).GetUsageReporterByHash(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, ErrUnauthenticated
	}
	if err != nil {
		return none, fmt.Errorf("find the computer: %w", err)
	}
	if !equal(row.TokenHash, hash) || !s.cfg.Allowed(row.GithubID, row.GithubLogin) {
		return none, ErrUnauthenticated
	}
	return UsageReporter{ID: row.ID, Name: row.Name, Account: row.Account, AgentType: row.AgentType}, nil
}
