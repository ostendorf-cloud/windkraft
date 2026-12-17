// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// errLoginTaken says another GitHub account holds the login.
var errLoginTaken = errors.New("the login belongs to another account")

// Cleanup deletes the sessions that expired by lifetime or by idle time and
// the sign-ins that were never finished.
func (s *Service) Cleanup(ctx context.Context) error {
	now := s.now()
	if _, err := s.db.Exec(ctx, `DELETE FROM web_sessions WHERE expires_at <= $1 OR last_seen_at <= $2`,
		now, now.Add(-s.cfg.SessionIdleTimeout)); err != nil {
		return fmt.Errorf("delete expired sessions: %w", err)
	}
	if _, err := s.db.Exec(ctx, `DELETE FROM login_attempts WHERE expires_at <= $1`, now); err != nil {
		return fmt.Errorf("delete old sign-ins: %w", err)
	}
	return nil
}

// RunCleanup calls Cleanup now and then every interval, until ctx ends.
func (s *Service) RunCleanup(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.Cleanup(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "clean-up of expired sessions failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) sessionByHash(ctx context.Context, hash []byte) (sessionRow, error) {
	var r sessionRow
	err := s.db.QueryRow(ctx, `
		SELECT s.id, s.token_hash, s.last_seen_at, s.expires_at,
		       u.id, u.github_id, u.github_login, u.name, u.avatar_url
		FROM web_sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1`, hash).
		Scan(&r.id, &r.tokenHash, &r.lastSeenAt, &r.expiresAt,
			&r.user.ID, &r.user.GitHubID, &r.user.Login, &r.user.Name, &r.user.AvatarURL)
	return r, err
}

func (s *Service) deleteSession(ctx context.Context, id uuid.UUID) error {
	_, err := s.db.Exec(ctx, `DELETE FROM web_sessions WHERE id = $1`, id)
	return err
}

func (s *Service) touchSession(ctx context.Context, id uuid.UUID, now time.Time) error {
	_, err := s.db.Exec(ctx, `
		UPDATE web_sessions SET last_seen_at = $2, updated_at = $2
		WHERE id = $1 AND last_seen_at < $2`, id, now)
	return err
}

func (s *Service) insertLoginAttempt(ctx context.Context, stateHash []byte, verifier, returnTo string, now time.Time) error {
	id, err := s.newID()
	if err != nil {
		return fmt.Errorf("make an ID: %w", err)
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO login_attempts (id, state_hash, code_verifier, return_to, expires_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)`,
		id, stateHash, verifier, returnTo, now.Add(loginAttemptTTL), now)
	return err
}

// consumeLoginAttempt deletes and returns the sign-in of a state, so a state
// works once. The row is gone even when it had expired.
func (s *Service) consumeLoginAttempt(ctx context.Context, stateHash []byte) (verifier, returnTo string, expiresAt time.Time, err error) {
	err = s.db.QueryRow(ctx, `
		DELETE FROM login_attempts WHERE state_hash = $1
		RETURNING code_verifier, return_to, expires_at`, stateHash).
		Scan(&verifier, &returnTo, &expiresAt)
	return verifier, returnTo, expiresAt, err
}

// startSession stores the user and a new session in one transaction. The
// session the browser held before is deleted: a sign-in always makes a new one.
func (s *Service) startSession(ctx context.Context, gh githubUser, tokenHash, oldHash []byte) (User, error) {
	now := s.now()
	userID, err := s.newID()
	if err != nil {
		return User{}, fmt.Errorf("make an ID: %w", err)
	}
	sessionID, err := s.newID()
	if err != nil {
		return User{}, fmt.Errorf("make an ID: %w", err)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return User{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	// A login is pinned to the account that used it first. Another account that
	// holds the name now, or took it later, is refused.
	var holder int64
	switch err := tx.QueryRow(ctx, `SELECT github_id FROM users WHERE lower(github_login) = lower($1)`, gh.Login).Scan(&holder); {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return User{}, fmt.Errorf("look up the login: %w", err)
	case holder != gh.ID && !slices.Contains(s.cfg.AllowedGitHubIDs, gh.ID):
		return User{}, errLoginTaken
	case holder != gh.ID:
		// The ID of this person is on the list, so it wins over a stale row
		// that still holds the login: the old account was renamed. The row
		// keeps a name no GitHub login can have.
		if _, err := tx.Exec(ctx, `UPDATE users SET github_login = '!' || github_id::text, updated_at = $2
			WHERE github_id = $1`, holder, now); err != nil {
			return User{}, fmt.Errorf("clear the stale login: %w", err)
		}
	}

	u := User{GitHubID: gh.ID}
	err = tx.QueryRow(ctx, `
		INSERT INTO users (id, github_id, github_login, name, avatar_url, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)
		ON CONFLICT (github_id) DO UPDATE
		SET github_login = EXCLUDED.github_login, name = EXCLUDED.name,
		    avatar_url = EXCLUDED.avatar_url, updated_at = EXCLUDED.updated_at
		RETURNING id, github_login, name, avatar_url`,
		userID, gh.ID, gh.Login, gh.Name, gh.AvatarURL, now).
		Scan(&u.ID, &u.Login, &u.Name, &u.AvatarURL)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "users_github_login_lower_idx" {
		return User{}, errLoginTaken // Another sign-in took the login in the meantime.
	}
	if err != nil {
		return User{}, fmt.Errorf("store the user: %w", err)
	}
	if len(oldHash) > 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM web_sessions WHERE token_hash = $1`, oldHash); err != nil {
			return User{}, fmt.Errorf("delete the old session: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO web_sessions (id, token_hash, user_id, last_seen_at, expires_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $4, $4)`,
		sessionID, tokenHash, u.ID, now, now.Add(s.cfg.SessionLifetime)); err != nil {
		return User{}, fmt.Errorf("store the session: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, fmt.Errorf("commit: %w", err)
	}
	return u, nil
}
