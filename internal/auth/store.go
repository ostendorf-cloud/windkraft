// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// errLoginTaken says another GitHub account holds the login.
var errLoginTaken = errors.New("the login belongs to another account")

// Cleanup deletes the sessions that expired by lifetime or by idle time and
// the sign-ins that were never finished.
func (s *Service) Cleanup(ctx context.Context) error {
	now := s.now()
	q := sqlcgen.New(s.db)
	if err := q.DeleteExpiredWebSessions(ctx, sqlcgen.DeleteExpiredWebSessionsParams{
		Now: now, IdleCutoff: now.Add(-s.cfg.SessionIdleTimeout),
	}); err != nil {
		return fmt.Errorf("delete expired sessions: %w", err)
	}
	if err := q.DeleteExpiredLoginAttempts(ctx, now); err != nil {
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
	row, err := sqlcgen.New(s.db).WebSessionByHash(ctx, hash)
	if err != nil {
		return sessionRow{}, err
	}
	return sessionRow{
		id: row.ID, tokenHash: row.TokenHash, lastSeenAt: row.LastSeenAt, expiresAt: row.ExpiresAt,
		user: User{ID: row.UserID, GitHubID: row.GithubID, Login: row.GithubLogin, Name: row.Name, AvatarURL: row.AvatarUrl},
	}, nil
}

func (s *Service) deleteSession(ctx context.Context, id uuid.UUID) error {
	return sqlcgen.New(s.db).DeleteWebSession(ctx, id)
}

func (s *Service) touchSession(ctx context.Context, id uuid.UUID, now time.Time) error {
	return sqlcgen.New(s.db).TouchWebSession(ctx, sqlcgen.TouchWebSessionParams{ID: id, Now: now})
}

func (s *Service) insertLoginAttempt(ctx context.Context, stateHash []byte, verifier, returnTo string, now time.Time) error {
	id, err := s.newID()
	if err != nil {
		return fmt.Errorf("make an ID: %w", err)
	}
	return sqlcgen.New(s.db).InsertLoginAttempt(ctx, sqlcgen.InsertLoginAttemptParams{
		ID: id, StateHash: stateHash, CodeVerifier: verifier, ReturnTo: returnTo,
		ExpiresAt: now.Add(loginAttemptTTL), CreatedAt: now,
	})
}

// consumeLoginAttempt deletes and returns the sign-in of a state, so a state
// works once. The row is gone even when it had expired.
func (s *Service) consumeLoginAttempt(ctx context.Context, stateHash []byte) (verifier, returnTo string, expiresAt time.Time, err error) {
	row, err := sqlcgen.New(s.db).ConsumeLoginAttempt(ctx, stateHash)
	return row.CodeVerifier, row.ReturnTo, row.ExpiresAt, err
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

	var u User
	err = db.InTx(ctx, s.db, func(q *sqlcgen.Queries) error {
		// A login is pinned to the account that used it first. Another account that
		// holds the name now, or took it later, is refused.
		holder, err := q.GitHubLoginOwner(ctx, gh.Login)
		switch {
		case db.IsNoRows(err):
		case err != nil:
			return fmt.Errorf("look up the login: %w", err)
		case holder != gh.ID && !slices.Contains(s.cfg.AllowedGitHubIDs, gh.ID):
			return errLoginTaken
		case holder != gh.ID:
			// The ID of this person is on the list, so it wins over a stale row
			// that still holds the login: the old account was renamed. The row
			// keeps a name no GitHub login can have.
			if err := q.ClearStaleLogin(ctx, sqlcgen.ClearStaleLoginParams{GithubID: holder, Now: now}); err != nil {
				return fmt.Errorf("clear the stale login: %w", err)
			}
		}

		row, err := q.UpsertSignInUser(ctx, sqlcgen.UpsertSignInUserParams{
			ID: userID, GithubID: gh.ID, GithubLogin: gh.Login, Name: gh.Name, AvatarUrl: gh.AvatarURL, CreatedAt: now,
		})
		if db.IsUniqueViolation(err, "users_github_login_lower_idx") {
			return errLoginTaken // Another sign-in took the login in the meantime.
		}
		if err != nil {
			return fmt.Errorf("store the user: %w", err)
		}
		if len(oldHash) > 0 {
			if err := q.DeleteWebSessionByHash(ctx, oldHash); err != nil {
				return fmt.Errorf("delete the old session: %w", err)
			}
		}
		if err := q.InsertWebSession(ctx, sqlcgen.InsertWebSessionParams{
			ID: sessionID, TokenHash: tokenHash, UserID: row.ID, Now: now, ExpiresAt: now.Add(s.cfg.SessionLifetime),
		}); err != nil {
			return fmt.Errorf("store the session: %w", err)
		}
		u = User{ID: row.ID, GitHubID: gh.ID, Login: row.GithubLogin, Name: row.Name, AvatarURL: row.AvatarUrl}
		return nil
	})
	if err != nil {
		return User{}, err
	}
	return u, nil
}
