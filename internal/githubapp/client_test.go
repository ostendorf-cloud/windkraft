// SPDX-License-Identifier: Elastic-2.0

package githubapp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testToken = "ghs_secret_token"

type stub struct {
	t         *testing.T
	key       *rsa.PrivateKey
	installed bool
	limit     bool
	tokens    atomic.Int32
	requests  atomic.Int32
	runs      int
	// refuseRuns is the status of every answer to the check runs, when set.
	refuseRuns int
}

func (s *stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.requests.Add(1)
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch {
	case s.limit:
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	case r.URL.Path == "/repos/o/r/installation":
		claims := jwt.RegisteredClaims{}
		if _, err := jwt.ParseWithClaims(bearer, &claims, func(*jwt.Token) (any, error) { return &s.key.PublicKey, nil },
			jwt.WithValidMethods([]string{"RS256"})); err != nil || claims.Issuer != "42" ||
			claims.ExpiresAt.Sub(claims.IssuedAt.Time) > 10*time.Minute {
			s.t.Errorf("bad App token: %v %+v", err, claims)
		}
		if !s.installed {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"id":7}`))
	case r.URL.Path == "/app/installations/7/access_tokens":
		var body struct {
			Repositories []string          `json:"repositories"`
			Permissions  map[string]string `json:"permissions"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Repositories) != 1 || body.Repositories[0] != "r" || len(body.Permissions) != 2 ||
			body.Permissions["checks"] != "read" || body.Permissions["contents"] != "read" {
			s.t.Errorf("the token is not limited: %+v", body)
		}
		s.tokens.Add(1)
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"token":%q,"expires_at":%q}`, testToken, time.Now().Add(time.Hour).Format(time.RFC3339))
	case bearer != testToken:
		w.WriteHeader(http.StatusUnauthorized)
	case r.URL.Path == "/repos/o/r/git/ref/heads/release/1":
		_, _ = w.Write([]byte(`{"object":{"sha":"0123456789abcdef"}}`))
	case r.URL.Path == "/repos/o/r/commits/0123456789abcdef/check-runs" && s.refuseRuns != 0:
		w.WriteHeader(s.refuseRuns)
	case r.URL.Path == "/repos/o/r/commits/0123456789abcdef/check-runs":
		if r.URL.Query().Get("filter") != "latest" || r.URL.Query().Get("per_page") != "100" {
			s.t.Errorf("query = %s", r.URL.RawQuery)
		}
		var page int
		_, _ = fmt.Sscan(r.URL.Query().Get("page"), &page)
		var runs []map[string]string
		for i := (page - 1) * 100; i < min(page*100, s.runs); i++ {
			runs = append(runs, map[string]string{"name": fmt.Sprintf("job %d", i), "status": "completed", "conclusion": "success"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total_count": s.runs, "check_runs": runs})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newStub(t *testing.T) (*stub, *Client) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &stub{t: t, key: key, installed: true, runs: 250}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return s, New(Options{AppID: "42", Key: key, APIURL: srv.URL})
}

func TestLookReadsEveryPageWithOneToken(t *testing.T) {
	t.Parallel()
	s, c := newStub(t)
	for range 2 {
		head, err := c.Look(context.Background(), "o", "r", "release/1")
		if err != nil {
			t.Fatal(err)
		}
		if head.SHA != "0123456789abcdef" || len(head.Runs) != 250 {
			t.Fatalf("head = %s with %d runs", head.SHA, len(head.Runs))
		}
	}
	if n := s.tokens.Load(); n != 1 {
		t.Errorf("tokens = %d, want 1", n)
	}
}

func TestLookTooManyRuns(t *testing.T) {
	t.Parallel()
	s, c := newStub(t)
	s.runs = 1001
	if _, err := c.Look(context.Background(), "o", "r", "release/1"); err == nil {
		t.Fatal("want an error: a part of the runs could hide a failed one")
	}
}

func TestLookNotInstalled(t *testing.T) {
	t.Parallel()
	s, c := newStub(t)
	s.installed = false
	if _, err := c.Look(context.Background(), "o", "r", "main"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("err = %v", err)
	}
}

// An App that was removed after the token was made is found on the next look,
// not only when the token ends.
func TestLookFindsARemovedAppOnTheNextLook(t *testing.T) {
	t.Parallel()
	for name, refuse := range map[string]struct {
		branch string
		runs   int
	}{
		"404 for the branch":     {branch: "gone"},
		"404 for the check runs": {branch: "release/1", runs: http.StatusNotFound},
		"401 for the check runs": {branch: "release/1", runs: http.StatusUnauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, c := newStub(t)
			if _, err := c.Look(context.Background(), "o", "r", "release/1"); err != nil {
				t.Fatal(err)
			}
			s.installed, s.refuseRuns = false, refuse.runs
			if _, err := c.Look(context.Background(), "o", "r", refuse.branch); err == nil {
				t.Fatal("want the refused answer")
			}
			if _, err := c.Look(context.Background(), "o", "r", refuse.branch); !errors.Is(err, ErrNotInstalled) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestLookAPILimit(t *testing.T) {
	t.Parallel()
	s, c := newStub(t)
	s.limit = true
	var limit *LimitError
	if _, err := c.Look(context.Background(), "o", "r", "main"); !errors.As(err, &limit) || time.Until(limit.Until) < time.Minute {
		t.Fatalf("err = %v", err)
	}
	before := s.requests.Load()
	if _, err := c.Look(context.Background(), "o", "r", "main"); !errors.As(err, &limit) {
		t.Fatalf("err = %v", err)
	}
	if s.requests.Load() != before {
		t.Error("the client asked again during the limit")
	}
}

func TestErrorsHoldNoSecret(t *testing.T) {
	t.Parallel()
	_, c := newStub(t)
	_, err := c.Look(context.Background(), "o", "r", "gone")
	if err == nil || strings.Contains(err.Error(), testToken) || strings.Contains(err.Error(), "eyJ") {
		t.Fatalf("err = %v", err)
	}
	c.base = "http://127.0.0.1:1"
	if _, err := c.Look(context.Background(), "o", "r", "main"); err == nil || strings.Contains(err.Error(), testToken) {
		t.Fatalf("err = %v", err)
	}
}
