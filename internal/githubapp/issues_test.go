// SPDX-License-Identifier: Elastic-2.0

package githubapp

import (
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func issueClient(t *testing.T, now *time.Time, handle func(http.ResponseWriter, *http.Request) bool) *Client {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handle(w, r) {
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/installation"):
			_, _ = io.WriteString(w, `{"id":7}`)
		case r.URL.Path == "/app/installations/7/access_tokens":
			_, _ = fmt.Fprintf(w, `{"token":"test","expires_at":%q}`, now.Add(time.Hour).Format(time.RFC3339))
		case strings.HasSuffix(r.URL.Path, "/issues"):
			_, _ = io.WriteString(w, "[]")
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	t.Cleanup(srv.Close)
	return New(Options{Key: key, AppID: "7", HTTP: srv.Client(), APIURL: srv.URL, Now: func() time.Time { return *now }})
}

func TestIssueTokensAndPages(t *testing.T) {
	t.Parallel()
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	since := now.In(time.FixedZone("east", 3600))
	var mints atomic.Int32
	c := issueClient(t, &now, func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/access_tokens") {
			n := mints.Add(1)
			repo := "one"
			if n == 2 {
				repo = "two"
			}
			raw, err := io.ReadAll(r.Body)
			want := fmt.Sprintf(`{"permissions":{"issues":"write","metadata":"read"},"repositories":[%q]}`, repo)
			if err != nil || string(raw) != want {
				t.Errorf("mint %d, want %s, got %s (%v)", n, want, raw, err)
			}
		}
		if !strings.HasSuffix(r.URL.Path, "/issues") {
			return false
		}
		q := r.URL.Query()
		if q.Get("since") != "2030-01-01T00:00:00Z" || q.Get("per_page") != "100" || q.Get("state") != "open" {
			t.Error("wrong list query")
		}
		switch q.Get("page") {
		case "1":
			_, _ = io.WriteString(w, "["+strings.Repeat(`{"pull_request":{}},`, 99)+`{"number":1}]`)
		case "2":
			_, _ = io.WriteString(w, `[{"number":2}]`)
		default:
			t.Error("unexpected page")
		}
		return true
	})
	for i, repo := range []string{"O/one", "o/ONE", "o/two", "o/one"} {
		if i == 3 {
			now = now.Add(55 * time.Minute)
		}
		got, err := c.ListIssues(t.Context(), repo, since)
		if err != nil || len(got) != 2 || got[0].Number != 1 || got[1].Number != 2 {
			t.Fatalf("issues %v, %v", got, err)
		}
	}
	if mints.Load() != 3 {
		t.Errorf("mints %d, want 3", mints.Load())
	}
}

func TestIssueLimitAtEveryStage(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"installation", "access_tokens", "permission", "issues", "comments/1", "2/comments"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
			var requests atomic.Int32
			var limited atomic.Bool
			c := issueClient(t, &now, func(w http.ResponseWriter, r *http.Request) bool {
				requests.Add(1)
				if strings.HasSuffix(r.URL.Path, "/"+stage) && !limited.Swap(true) {
					w.Header().Set("X-RateLimit-Remaining", "0")
					w.Header().Set("X-RateLimit-Reset", fmt.Sprint(now.Add(2*time.Hour).Unix()))
					w.WriteHeader(403)
					return true
				}
				return false
			})
			var err error
			switch stage {
			case "permission":
				_, _, err = c.Collaborator(t.Context(), "O/r", "user")
			case "comments/1":
				err = c.EditComment(t.Context(), "O/r", 1, "text")
			case "2/comments":
				_, err = c.CreateComment(t.Context(), "O/r", 2, "text")
			default:
				_, err = c.ListIssues(t.Context(), "O/r", now)
			}
			var limit *LimitError
			if !errors.As(err, &limit) || !limit.Until.Equal(now.Add(2*time.Hour)) {
				t.Fatalf("limit = %v", err)
			}
			n := requests.Load()
			now = limit.Until.Add(-time.Second)
			if _, err = c.ListIssues(t.Context(), "o/next", now); !errors.As(err, &limit) || requests.Load() != n {
				t.Fatalf("cooldown %v, requests %d, want %d", err, requests.Load(), n)
			}
			if _, err = c.ListIssues(t.Context(), "other/r", now); err != nil {
				t.Fatal(err)
			}
			_, checks := newStub(t)
			if _, err = checks.Look(t.Context(), "o", "r", "release/1"); err != nil {
				t.Fatal(err)
			}
			now = limit.Until
			if _, err = c.ListIssues(t.Context(), "o/next", now); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestIssueLimitStopsInFlightOperations(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"installation", "access_tokens", "page", "retry", "shorter limit"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
			started, resume := make(chan struct{}), make(chan struct{})
			var requests atomic.Int32
			c := issueClient(t, &now, func(w http.ResponseWriter, r *http.Request) bool {
				requests.Add(1)
				if r.URL.Path == "/repos/O/b/installation" {
					w.Header().Set("Retry-After", "7200")
					w.WriteHeader(429)
					return true
				}
				if (stage == "installation" || stage == "access_tokens") && !strings.HasSuffix(r.URL.Path, "/"+stage) {
					return false
				}
				if stage != "installation" && stage != "access_tokens" && !strings.HasSuffix(r.URL.Path, "/issues") {
					return false
				}
				select {
				case <-started:
					w.WriteHeader(500)
					return true
				default:
					close(started)
				}
				<-resume
				switch stage {
				case "page":
					_, _ = io.WriteString(w, "["+strings.Repeat("{},", 99)+"{}]")
				case "retry":
					w.WriteHeader(401)
				case "shorter limit":
					w.WriteHeader(429)
				default:
					return false
				}
				return true
			})
			done := make(chan error, 1)
			go func() { _, err := c.ListIssues(t.Context(), "o/a", now); done <- err }()
			select {
			case <-started:
			case err := <-done:
				t.Fatalf("unexpected result %v", err)
			}
			_, err := c.ListIssues(t.Context(), "O/b", now)
			n := requests.Load()
			close(resume)
			for _, got := range []error{err, <-done} {
				var limit *LimitError
				if !errors.As(got, &limit) || !limit.Until.Equal(now.Add(2*time.Hour)) {
					t.Errorf("got %v, want the longer pause", got)
				}
			}
			if requests.Load() != n {
				t.Error("sent a request during cooldown")
			}
		})
	}
}

func TestIssueReinstallAndMissingComment(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"installation", "redirect", "mint", "mint race", "permission", "permission after reinstall", "edit", "unauthorized", "uncertain", "too many pages"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
			var mints, calls atomic.Int32
			c := issueClient(t, &now, func(w http.ResponseWriter, r *http.Request) bool {
				switch {
				case strings.HasSuffix(r.URL.Path, "/installation"):
					if stage == "installation" {
						w.WriteHeader(404)
						return true
					}
					if stage == "redirect" {
						w.Header().Set("Location", "/unexpected")
						w.WriteHeader(301)
						return true
					}
					return false
				case strings.HasSuffix(r.URL.Path, "/access_tokens"):
					n := mints.Add(1)
					if stage == "mint" || stage == "mint race" && n == 1 {
						w.WriteHeader(404)
						return true
					}
					return false
				}
				n := calls.Add(1)
				switch {
				case stage == "too many pages":
					_, _ = io.WriteString(w, "["+strings.Repeat("{},", 99)+"{}]")
				case stage == "uncertain":
					_, _ = io.WriteString(w, "broken")
				case stage == "permission after reinstall" && n == 1:
					w.WriteHeader(401)
				case stage == "permission after reinstall" && n == 2:
					w.WriteHeader(404)
				case stage == "edit" || stage == "permission" && n == 1:
					w.WriteHeader(404)
				case stage == "unauthorized" && n == 1:
					w.WriteHeader(401)
				default:
					_, _ = io.WriteString(w, `{"id":4,"permission":"read","user":{"id":8}}`)
				}
				return true
			})
			switch stage {
			case "too many pages":
				if issues, err := c.ListIssues(t.Context(), "o/r", now); err == nil || issues != nil || calls.Load() != 30 {
					t.Errorf("partial list: %d, %v", len(issues), err)
				}
			case "permission", "permission after reinstall":
				wantMints := int32(2)
				if stage == "permission after reinstall" {
					wantMints = 3
				}
				p, id, err := c.Collaborator(t.Context(), "o/r", "login")
				if err != nil || p != "read" || id != 8 || mints.Load() != wantMints {
					t.Errorf("permission %s %d %v", p, id, err)
				}
			case "uncertain":
				if _, err := c.CreateComment(t.Context(), "o/r", 1, "text"); !errors.Is(err, ErrCreateUncertain) || calls.Load() != 1 {
					t.Errorf("create: %v", err)
				}
			default:
				err := c.EditComment(t.Context(), "o/r", 1, "text")
				switch stage {
				case "installation", "redirect":
					if !errors.Is(err, ErrNotInstalled) {
						t.Errorf("installation: %v", err)
					}
				case "mint":
					if !hasStatus(err, 404) || mints.Load() != 2 || calls.Load() != 0 {
						t.Errorf("mint: %v", err)
					}
				case "edit":
					if !errors.Is(err, ErrCommentMissing) {
						t.Errorf("edit: %v", err)
					}
				default:
					if err != nil || mints.Load() != 2 {
						t.Errorf("retry: %v", err)
					}
				}
			}
		})
	}
}

func TestIssueTokenCacheSeparatesPermissionsAndApps(t *testing.T) {
	t.Parallel()
	s, c := newReleaseStub(t)
	other := New(Options{AppID: "43", Key: c.key, APIURL: c.base})
	for range 2 {
		for _, p := range []permissions{issuePermissions, branchPermissions, tagPermissions} {
			if _, err := c.token(t.Context(), "o", "r", p); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := other.token(t.Context(), "o", "r", issuePermissions); err != nil {
			t.Fatal(err)
		}
	}
	c.forget("O", "R")
	if _, err := c.token(t.Context(), "o", "r", issuePermissions); err != nil {
		t.Fatal(err)
	}
	want := []string{"map[issues:write metadata:read]", "map[checks:read contents:read]", "map[contents:read pull_requests:read]", "map[issues:write metadata:read]", "map[issues:write metadata:read]"}
	if !slices.Equal(s.permissions, want) {
		t.Errorf("minted %v, want %v", s.permissions, want)
	}
}
