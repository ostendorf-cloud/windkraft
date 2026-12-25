// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// sessionRow is a session joined with its user.
type sessionRow struct {
	id         uuid.UUID
	tokenHash  []byte
	lastSeenAt time.Time
	expiresAt  time.Time
	user       User
}

// validToken reports whether a value has the shape of a session token, so a
// malformed cookie never reaches the database.
func validToken(token string) bool {
	if len(token) != 43 {
		return false
	}
	for _, c := range token {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// Authenticate finds the user of a session token. It returns
// ErrUnauthenticated when the token is unknown, expired or idle, or when the
// user is no longer on the list of allowed logins. An expired session is
// deleted. The time of the last use is updated at most once a minute.
func (s *Service) Authenticate(ctx context.Context, token string) (User, uuid.UUID, error) {
	row, err := s.findSession(ctx, token)
	if err != nil {
		return User{}, uuid.Nil, err
	}
	if now := s.now(); now.Sub(row.lastSeenAt) >= touchInterval {
		// The session is valid either way: a failed update must not sign the person out.
		if err := s.touchSession(ctx, row.id, now); err != nil {
			s.log.WarnContext(ctx, "update of the last use of a session failed", "error", err)
		}
	}
	return row.user, row.id, nil
}

// CheckSession is Authenticate without the use: it leaves the time of the last
// use as it is. An open connection asks with it whether its session still holds,
// which must not keep an idle session alive.
func (s *Service) CheckSession(ctx context.Context, token string) error {
	_, err := s.findSession(ctx, token)
	return err
}

// findSession returns the valid session of a token, or ErrUnauthenticated.
func (s *Service) findSession(ctx context.Context, token string) (sessionRow, error) {
	if !validToken(token) {
		return sessionRow{}, ErrUnauthenticated
	}
	hash := hashToken(token)
	row, err := s.sessionByHash(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return sessionRow{}, ErrUnauthenticated
	}
	if err != nil {
		return sessionRow{}, fmt.Errorf("find the session: %w", err)
	}
	// The lookup went by the hash already. The comparison keeps the check of
	// the secret in one place that does not depend on the database.
	if !equal(row.tokenHash, hash) {
		return sessionRow{}, ErrUnauthenticated
	}

	now := s.now()
	if !now.Before(row.expiresAt) || !now.Before(row.lastSeenAt.Add(s.cfg.SessionIdleTimeout)) {
		if err := s.deleteSession(ctx, row.id); err != nil {
			return sessionRow{}, fmt.Errorf("delete an expired session: %w", err)
		}
		return sessionRow{}, ErrUnauthenticated
	}
	if !s.cfg.Allowed(row.user.GitHubID, row.user.Login) {
		// The person left the list: the session goes with it.
		if err := s.deleteSession(ctx, row.id); err != nil {
			return sessionRow{}, fmt.Errorf("delete a session of a person who is not allowed: %w", err)
		}
		return sessionRow{}, ErrUnauthenticated
	}
	return row, nil
}

// Logout deletes a session.
func (s *Service) Logout(ctx context.Context, id uuid.UUID) error {
	if err := s.deleteSession(ctx, id); err != nil {
		return fmt.Errorf("delete the session: %w", err)
	}
	return nil
}

// SessionCookieName is the name of the session cookie.
func (s *Service) SessionCookieName() string { return s.cfg.SessionCookieName() }

// LoginCookieName is the name of the cookie that binds the sign-in with this
// state to its browser. Every started sign-in has its own cookie, so two tabs
// do not break each other.
func (s *Service) LoginCookieName(state string) string {
	sum := hashToken(state)
	return s.cfg.LoginCookieName(hex.EncodeToString(sum[:4]))
}

// newCookie builds a cookie with the attributes every cookie of the service has.
func (s *Service) newCookie(name, value string, maxAge time.Duration) *http.Cookie {
	c := &http.Cookie{ //nolint:gosec // Secure is off only in the local mode that the configuration limits to loopback addresses.
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   !s.cfg.InsecureCookies,
		SameSite: http.SameSiteLaxMode,
	}
	if maxAge > 0 {
		c.MaxAge = int(maxAge / time.Second)
		c.Expires = s.now().Add(maxAge)
	}
	return c
}

// maxLoginCookies is how many login cookies a request may carry before the
// next sign-in removes them all, so abandoned sign-ins cannot grow the cookie
// header without bound.
const maxLoginCookies = 5

// StaleLoginCookies returns the cookies that remove every login cookie of a
// request when it carries more than five. Otherwise it returns nil.
func (s *Service) StaleLoginCookies(cookies []*http.Cookie) []*http.Cookie {
	prefix := s.cfg.LoginCookieName("")
	var out []*http.Cookie
	for _, c := range cookies {
		if strings.HasPrefix(c.Name, prefix) {
			out = append(out, s.clear(c.Name))
		}
	}
	if len(out) <= maxLoginCookies {
		return nil
	}
	return out
}

// ClearSessionCookie returns the cookie that removes the session cookie.
func (s *Service) ClearSessionCookie() *http.Cookie { return s.clear(s.cfg.SessionCookieName()) }

func (s *Service) clear(name string) *http.Cookie {
	c := s.newCookie(name, "", 0) //nolint:gosec // The attributes are set in newCookie.
	c.MaxAge = -1
	c.Expires = time.Unix(0, 0)
	return c
}
